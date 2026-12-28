package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Pointers preserve the distinction between a reported zero and missing usage.
type creditBalance struct {
	CurrentUsage, CurrentUsageWithPrecision *float64
	UsageLimit, UsageLimitWithPrecision     *float64
}

type usageItem struct {
	creditBalance
	ResourceType  string
	NextDateReset json.RawMessage
	FreeTrialInfo *struct {
		creditBalance
		FreeTrialStatus string
		FreeTrialExpiry json.RawMessage
	}
	Bonuses []struct {
		creditBalance
		Status, DisplayName string
		ExpiresAt           json.RawMessage
	}
}

type usageReport struct {
	UserInfo           struct{ UserID, Email string }
	SubscriptionInfo   struct{ SubscriptionTitle, Type string }
	NextDateReset      json.RawMessage
	UsageBreakdownList []usageItem
}

func (c client) usageLimits(k credential, identity bool) (usageReport, error) {
	var usage usageReport
	query := url.Values{"resourceType": {"AGENTIC_REQUEST"}}
	if identity {
		query.Set("isEmailRequired", "true")
	}
	target, err := metadataURL(k, false, query)
	if err != nil {
		return usage, err
	}
	err = c.metadataJSON(k, target, nil, &usage)
	return usage, err
}

func creditTime(raw json.RawMessage) time.Time {
	value := strings.Trim(string(raw), `"`)
	if ts, err := time.Parse(time.RFC3339, value); err == nil {
		return ts.UTC()
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return time.Time{}
	}
	if n > 1e12 {
		n /= 1000
	}
	if n >= 253402300800 {
		return time.Time{}
	}
	return time.Unix(int64(n), 0).UTC()
}

func (c client) quota(k credential) (api.QuotaFetchResponse, error) {
	usage, err := c.usageLimits(k, false)
	if err != nil {
		return api.QuotaFetchResponse{}, err
	}
	return usage.quotaAt(time.Now())
}

func (u usageReport) quotaAt(now time.Time) (api.QuotaFetchResponse, error) {
	var out api.QuotaFetchResponse
	if title := strings.TrimSpace(cmp.Or(u.SubscriptionInfo.SubscriptionTitle, u.SubscriptionInfo.Type)); title != "" {
		out.Subscription = &api.QuotaSubscription{Plan: title, TierName: title, TierID: u.SubscriptionInfo.Type}
	}
	var used, total, left float64
	for _, item := range u.UsageBreakdownList {
		if !strings.EqualFold(item.ResourceType, "CREDIT") {
			continue
		}
		group := api.QuotaGroup{DisplayName: "Kiro 积分"}
		add := func(window, label string, b creditBalance, expiry time.Time) error {
			n, cap := cmp.Or(b.CurrentUsageWithPrecision, b.CurrentUsage), cmp.Or(b.UsageLimitWithPrecision, b.UsageLimit)
			if n == nil || cap == nil || *n < 0 || *cap < 0 {
				return errors.New("Kiro 积分用量或上限缺失")
			}
			remaining := max(0, *cap-*n)
			bucket := api.QuotaBucket{Window: window, Description: fmt.Sprintf("%s · 已用 %g / %g", label, *n, *cap)}
			if *cap > 0 {
				bucket.RemainingFraction = remaining / *cap
			}
			if !expiry.IsZero() {
				bucket.ResetTime = expiry.Format(time.RFC3339)
			}
			group.Buckets = append(group.Buckets, bucket)
			used += *n
			total += *cap
			left += remaining
			return nil
		}
		reset := creditTime(item.NextDateReset)
		if reset.IsZero() {
			reset = creditTime(u.NextDateReset)
		}
		if err := add("monthly", "套餐积分", item.creditBalance, reset); err != nil {
			return api.QuotaFetchResponse{}, err
		}
		if trial := item.FreeTrialInfo; trial != nil && strings.EqualFold(trial.FreeTrialStatus, "ACTIVE") {
			expiry := creditTime(trial.FreeTrialExpiry)
			if expiry.IsZero() || expiry.After(now) {
				if err := add("free_trial", "试用积分", trial.creditBalance, expiry); err != nil {
					return api.QuotaFetchResponse{}, err
				}
			}
		}
		for i, bonus := range item.Bonuses {
			expiry := creditTime(bonus.ExpiresAt)
			if !strings.EqualFold(bonus.Status, "ACTIVE") || (!expiry.IsZero() && !expiry.After(now)) {
				continue
			}
			if err := add(fmt.Sprintf("bonus_%d", i+1), cmp.Or(strings.TrimSpace(bonus.DisplayName), "赠送积分"), bonus.creditBalance, expiry); err != nil {
				return api.QuotaFetchResponse{}, err
			}
		}
		out.Groups = append(out.Groups, group)
	}
	if len(out.Groups) == 0 {
		return api.QuotaFetchResponse{}, errors.New("Kiro 未返回积分信息")
	}
	for _, m := range []api.QuotaMetric{
		{Key: "credit_remaining", Label: "剩余积分", Value: left},
		{Key: "credit_used", Label: "已用积分", Value: used},
		{Key: "credit_limit", Label: "总积分", Value: total},
	} {
		m.Unit = "credits"
		m.Format = "number"
		if math.IsInf(m.Value*1e6, 0) {
			return api.QuotaFetchResponse{}, errors.New("Kiro 积分数值异常")
		}
		m.Value = math.Round(m.Value*1e6) / 1e6
		out.Summary = append(out.Summary, m)
	}
	return out, nil
}
