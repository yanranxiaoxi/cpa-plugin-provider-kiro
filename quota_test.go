package main

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"

	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestBillingQuota(t *testing.T) {
	c := billingClient(t, func(u *url.URL, r api.HTTPRequest) (int, string) {
		if r.Method != "GET" || u.Host != "q.us-east-1.amazonaws.com" || u.Path != "/getUsageLimits" || u.Query().Get("resourceType") != "AGENTIC_REQUEST" || u.Query().Get("origin") != "AI_EDITOR" || u.Query().Has("isEmailRequired") {
			t.Fatal(u)
		}
		return 200, `{"nextDateReset":1793491200.0,"subscriptionInfo":{"subscriptionTitle":"KIRO FREE","type":"FREE"},"usageBreakdownList":[
 {"resourceType":"OTHER","currentUsage":10,"usageLimit":10},
 {"resourceType":"CREDIT","currentUsage":3,"currentUsageWithPrecision":2.79,"usageLimit":999,"usageLimitWithPrecision":50,
 "freeTrialInfo":{"freeTrialStatus":"ACTIVE","freeTrialExpiry":"2999-12-01T00:00:00Z","usageLimitWithPrecision":40,"currentUsageWithPrecision":10},
 "bonuses":[{"status":"ACTIVE","displayName":"Bonus","usageLimit":8,"currentUsage":1,"expiresAt":32472144000000},{"status":"EXPIRED","usageLimit":300,"currentUsage":0},{"status":"ACTIVE","expiresAt":1,"usageLimit":5,"currentUsage":0}]}]}`
	})
	out, e := c.quota(billingAccount())
	if e != nil || out.Subscription == nil || out.Subscription.Plan != "KIRO FREE" || len(out.Groups) != 1 || len(out.Groups[0].Buckets) != 3 || len(out.Summary) != 3 {
		t.Fatal(e, out)
	}
	b := out.Groups[0].Buckets
	if b[0].ResetTime != "2026-11-01T00:00:00Z" || b[0].RemainingFraction != 0.9442 || b[1].RemainingFraction != 0.75 || b[2].RemainingFraction != 0.875 || b[2].ResetTime != "2999-01-01T00:00:00Z" {
		t.Fatal(b)
	}
	if out.Summary[0].Value != 84.21 || out.Summary[1].Value != 13.79 || out.Summary[2].Value != 98 {
		t.Fatal(out.Summary)
	}
}
func TestBillingQuotaRejectsMissingBalances(t *testing.T) {
	for _, raw := range []string{`{}`, `{"usageBreakdownList":[{"resourceType":"CREDIT","usageLimit":20}]}`, `{"usageBreakdownList":[{"resourceType":"CREDIT","currentUsage":0}]}`, `{"usageBreakdownList":[{"resourceType":"CREDIT","usageLimit":20,"currentUsage":-1}]}`} {
		var doc usageReport
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		if out, err := doc.quotaAt(time.Now()); err == nil || len(out.Summary) > 0 {
			t.Fatal("missing credit reported as zero")
		}
	}
}
func TestBillingQuotaKnownZeroAndOverage(t *testing.T) {
	var doc usageReport
	if err := json.Unmarshal([]byte(`{"usageBreakdownList":[{"resourceType":"CREDIT","currentUsage":1,"currentUsageWithPrecision":0,"usageLimit":0,"bonuses":[{"status":"ACTIVE","currentUsage":5,"usageLimit":2}]}]}`), &doc); err != nil {
		t.Fatal(err)
	}
	out, err := doc.quotaAt(time.Now())
	if err != nil || out.Summary[0].Value != 0 || out.Summary[1].Value != 5 || out.Groups[0].Buckets[0].RemainingFraction != 0 || out.Groups[0].Buckets[1].RemainingFraction != 0 {
		t.Fatal(err, out)
	}
}
