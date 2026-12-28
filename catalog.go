package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Keep profile-scoped calls on the control plane of the profile's region.
// The OIDC registration region can differ and must not be overwritten.
func controlPlane(region string) (string, error) {
	switch region {
	case "us-east-1", "eu-central-1":
		return "https://management." + region + ".kiro.dev", nil
	default:
		return "", errors.New("Kiro 不支持此管理区域，请检查组织区域设置")
	}
}

func profilePlane(profile string) (string, error) {
	fields := strings.SplitN(profile, ":", 6)
	if len(fields) != 6 || fields[0] != "arn" || fields[1] != "aws" || (fields[2] != "codewhisperer" && fields[2] != "kiro") || fields[4] == "" || !strings.HasPrefix(fields[5], "profile/") || len(fields[5]) <= len("profile/") || strings.IndexFunc(profile, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", errors.New("Kiro 账号档案标识无效")
	}
	return controlPlane(fields[3])
}

func metadataURL(k credential, models bool, query url.Values) (string, error) {
	path := "/getUsageLimits"
	if models {
		path = "/ListAvailableModels"
	}
	if !validRegion(k.Region) {
		return "", errors.New("Kiro 区域无效")
	}
	base := k.endpoint()
	if k.Profile != "" {
		var err error
		base, err = profilePlane(k.Profile)
		if err != nil {
			return "", err
		}
		query.Set("profileArn", k.Profile)
		if models {
			path = "/listAvailableModels"
		}
	} else if k.OAuthProvider == idcID {
		return "", errors.New("Kiro 组织账号缺少档案，请重新授权")
	}
	query.Set("origin", "AI_EDITOR")
	return base + path + "?" + query.Encode(), nil
}

// Never forward the response body, request URL, or an opaque pagination token in errors.
func (c client) metadataJSON(k credential, target string, body []byte, out any) error {
	if k.Disabled || strings.TrimSpace(k.Access) == "" {
		return errors.New("Kiro 凭据已禁用或缺少访问令牌")
	}
	h := k.headers()
	h.Set("Accept", "application/json")
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
		h.Set("Content-Type", "application/json")
	}
	res, err := c.http(method, target, h, body)
	if err != nil {
		return errors.New("Kiro 服务连接失败，请检查网络")
	}
	if res.StatusCode != http.StatusOK {
		switch res.StatusCode {
		case 401:
			return abi.NewError("invalid_credential", "Kiro 授权失效，请续期或重新登录", 401)
		case 403:
			return abi.NewError("forbidden", "Kiro 拒绝访问，请检查账号与组织权限", 403)
		case 429:
			e := abi.NewError("rate_limit", "Kiro 请求过于频繁，请稍后重试", 429)
			e.Retryable = true
			if n, err := strconv.Atoi(res.Headers.Get("Retry-After")); err == nil && n > 0 {
				e.RetryAfterSeconds = n
			}
			return e
		default:
			e := abi.NewError("kiro_metadata", fmt.Sprintf("Kiro 信息查询失败（HTTP %d）", res.StatusCode), 502)
			e.Retryable = res.StatusCode >= 500
			return e
		}
	}
	if len(res.Body) > 4<<20 || json.Unmarshal(res.Body, out) != nil {
		return errors.New("Kiro 响应格式异常")
	}
	return nil
}

// Pagination is all-or-nothing: a failed page must not look like a smaller plan.
func metadataPages(page func(string) (string, error)) error {
	seen := map[string]bool{}
	cursor := ""
	for range 20 {
		next, err := page(cursor)
		if err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		if seen[next] || len(next) > 8192 {
			return errors.New("Kiro 分页标识异常")
		}
		seen[next] = true
		cursor = next
	}
	return errors.New("Kiro 查询超过分页上限")
}

func (c client) discover(k *credential) error {
	if k == nil {
		return errors.New("缺少 Kiro 凭据")
	}
	if k.Disabled || !validRegion(k.Region) || strings.TrimSpace(k.Access) == "" {
		return errors.New("Kiro 凭据不可用")
	}
	account := *k
	if account.OAuthProvider == idcID && account.Profile == "" {
		base, err := controlPlane(account.Region)
		if err != nil {
			return err
		}
		// Discovery is only unambiguous for a single profile. Never charge the
		// first organization in an arbitrary, potentially paginated list.
		err = metadataPages(func(cursor string) (string, error) {
			req := object{"maxResults": 10}
			if cursor != "" {
				req["nextToken"] = cursor
			}
			body, _ := json.Marshal(req)
			var resp struct {
				Profiles  []struct{ ARN, ProfileARN string }
				NextToken string
			}
			if err := c.metadataJSON(account, base+"/listAvailableProfiles", body, &resp); err != nil {
				return "", err
			}
			for _, p := range resp.Profiles {
				if v := strings.TrimSpace(cmp.Or(p.ARN, p.ProfileARN)); v != "" {
					if _, err := profilePlane(v); err != nil {
						return "", err
					}
					if account.Profile != "" && account.Profile != v {
						return "", errors.New("Kiro 存在多个组织档案，请明确选择档案后再接入")
					}
					account.Profile = v
				}
			}
			return resp.NextToken, nil
		})
		if err != nil {
			return err
		}
		if account.Profile == "" {
			return errors.New("Kiro 未返回可用组织档案，请确认组织区域和权限")
		}
		// Profile discovery and the optional identity lookup have separate permissions.
		k.Profile = account.Profile
	} else if account.Profile != "" {
		if _, err := profilePlane(account.Profile); err != nil {
			return err
		}
	}
	if account.UID == "" || account.Email == "" {
		usage, err := c.usageLimits(account, true)
		if err != nil {
			return err
		}
		uid := strings.TrimSpace(usage.UserInfo.UserID)
		email := strings.TrimSpace(usage.UserInfo.Email)
		if uid != "" && account.UID != "" && account.UID != uid {
			return errors.New("Kiro 授权账号不一致")
		}
		account.UID = cmp.Or(account.UID, uid)
		account.Email = cmp.Or(account.Email, email)
	}
	*k = account
	return nil
}

type catalogModel struct {
	ModelID, ModelName, Description, RateUnit string
	RateMultiplier                            *float64
	TokenLimits                               struct{ MaxInputTokens, MaxOutputTokens int64 }
	SupportedInputTypes, SupportedEfforts     []string
	AdditionalModelRequestFieldsSchema        json.RawMessage
}

func (m catalogModel) info() api.ModelInfo {
	id := strings.TrimSpace(m.ModelID)
	description := strings.TrimSpace(m.Description)
	if m.RateMultiplier != nil && *m.RateMultiplier >= 0 {
		rate := strconv.FormatFloat(*m.RateMultiplier, 'f', -1, 64) + "×"
		if unit := strings.TrimSpace(m.RateUnit); unit != "" && len(unit) <= 64 && strings.IndexFunc(unit, unicode.IsControl) < 0 {
			rate += " " + unit
		}
		if description != "" {
			description += " · "
		}
		description += rate
	}
	input := []string{"text"}
	for _, kind := range m.SupportedInputTypes {
		if strings.EqualFold(strings.TrimSpace(kind), "image") {
			input = append(input, "image")
			break
		}
	}
	in, out := max(0, m.TokenLimits.MaxInputTokens), max(0, m.TokenLimits.MaxOutputTokens)
	var schema struct {
		Properties map[string]struct {
			Maximum    int64
			Properties map[string]struct{ Enum []string }
		}
	}
	_ = json.Unmarshal(m.AdditionalModelRequestFieldsSchema, &schema)
	if out == 0 {
		out = max(0, schema.Properties["max_tokens"].Maximum)
	}
	efforts := m.SupportedEfforts
	for _, field := range []string{"output_config", "reasoning"} {
		if len(efforts) == 0 {
			efforts = schema.Properties[field].Properties["effort"].Enum
		}
	}
	var thinking api.ThinkingSupport
	for _, s := range efforts {
		v := strings.ToLower(strings.TrimSpace(s))
		switch v {
		case "off", "none", "disabled":
			thinking.ZeroAllowed = true
		case "auto", "adaptive":
			thinking.DynamicAllowed = true
		case "":
		default:
			if !slices.Contains(thinking.Levels, v) {
				thinking.Levels = append(thinking.Levels, v)
			}
		}
	}
	for _, kind := range schema.Properties["thinking"].Properties["type"].Enum {
		switch kind {
		case "adaptive":
			thinking.DynamicAllowed = true
		case "disabled":
			thinking.ZeroAllowed = true
		}
	}
	info := api.ModelInfo{
		ID: id, Object: "model", Type: provider, OwnedBy: provider, Name: id,
		DisplayName: cmp.Or(strings.TrimSpace(m.ModelName), id), Description: description,
		SupportedGenerationMethods: []string{"chat"},
		InputTokenLimit:            in, ContextLength: in, OutputTokenLimit: out, MaxCompletionTokens: out,
		SupportedInputModalities: input, SupportedOutputModalities: []string{"text"},
	}
	if len(thinking.Levels) > 0 || thinking.ZeroAllowed || thinking.DynamicAllowed {
		info.Thinking = &thinking
	}
	return info
}

func (c client) models(k credential) (api.ModelResponse, error) {
	out := api.ModelResponse{Provider: provider, Models: []api.ModelInfo{}}
	if k.Disabled {
		return out, nil
	}
	seen := map[string]bool{}
	err := metadataPages(func(cursor string) (string, error) {
		q := url.Values{}
		if cursor != "" {
			q.Set("nextToken", cursor)
		}
		target, err := metadataURL(k, true, q)
		if err != nil {
			return "", err
		}
		var page struct {
			Models    []catalogModel
			NextToken string
		}
		if err := c.metadataJSON(k, target, nil, &page); err != nil {
			return "", err
		}
		if page.Models == nil {
			return "", errors.New("Kiro 未返回模型目录")
		}
		for _, m := range page.Models {
			id := strings.TrimSpace(m.ModelID)
			if id == "" || seen[id] || strings.IndexFunc(id, unicode.IsControl) >= 0 {
				continue
			}
			seen[id] = true
			out.Models = append(out.Models, m.info())
		}
		return page.NextToken, nil
	})
	if err != nil {
		return api.ModelResponse{Provider: provider}, err
	}
	if len(out.Models) == 0 {
		return out, errors.New("Kiro 当前账号无可用模型")
	}
	return out, nil
}
