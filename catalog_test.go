package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const billingTestProfile = "arn:aws:codewhisperer:eu-central-1:123456789012:profile/demo"

func billingClient(t *testing.T, fn func(*url.URL, api.HTTPRequest) (int, string)) client {
	t.Helper()
	return client{callback: "billing-request", host: func(method string, raw []byte) ([]byte, error) {
		t.Helper()
		var req struct {
			api.HTTPRequest
			Callback string `json:"host_callback_id"`
		}
		if method != abi.MethodHostHTTPDo || json.Unmarshal(raw, &req) != nil || req.Callback != "billing-request" || req.Headers.Get("Authorization") != "Bearer fixture" || req.Headers.Get("User-Agent") != pluginID+"/"+version {
			t.Fatal("unexpected host request")
		}
		u, err := url.Parse(req.URL)
		if err != nil {
			t.Fatal(err)
		}
		status, body := fn(u, req.HTTPRequest)
		return json.Marshal(object{"ok": true, "result": api.HTTPResponse{StatusCode: status, Headers: http.Header{"Retry-After": {"7"}}, Body: []byte(body)}})
	}}
}
func billingAccount() credential {
	return credential{Region: "us-east-1", OAuthProvider: builderID, Access: "fixture"}
}
func TestBillingCatalogPagination(t *testing.T) {
	count := 0
	c := billingClient(t, func(u *url.URL, req api.HTTPRequest) (int, string) {
		count++
		if u.Host != "q.us-east-1.amazonaws.com" || u.Path != "/ListAvailableModels" || req.Method != "GET" || u.Query().Get("origin") != "AI_EDITOR" || u.Query().Has("profileArn") {
			t.Fatal(u)
		}
		if count == 1 {
			return 200, `{"models":[{"modelId":"first","modelName":"First","rateMultiplier":0,"rateUnit":"credits","supportedInputTypes":["TEXT","IMAGE"],"supportedEfforts":["off","LOW","low","high"],"tokenLimits":{"maxInputTokens":100000,"maxOutputTokens":4096}}],"nextToken":"a&b=+"}`
		}
		if u.Query().Get("nextToken") != "a&b=+" {
			t.Fatal("bad cursor")
		}
		return 200, `{"models":[{"modelId":"first"},{"modelId":"second","rateMultiplier":1.25,"additionalModelRequestFieldsSchema":{"properties":{"thinking":{"properties":{"type":{"enum":["adaptive","disabled"]}}},"output_config":{"properties":{"effort":{"enum":["medium","max"]}}},"max_tokens":{"maximum":2048}}}}]}`
	})
	out, err := c.models(billingAccount())
	if err != nil || out.Provider != provider || len(out.Models) != 2 || count != 2 {
		t.Fatal(count, err)
	}
	m := out.Models[0]
	if m.ID != "first" || m.Description != "0× credits" || m.ContextLength != 100000 || m.MaxCompletionTokens != 4096 || strings.Join(m.SupportedInputModalities, ",") != "text,image" || m.Thinking == nil || !m.Thinking.ZeroAllowed || strings.Join(m.Thinking.Levels, ",") != "low,high" {
		t.Fatal(m)
	}
	m = out.Models[1]
	if m.ID != "second" || m.Description != "1.25×" || m.Thinking == nil || !m.Thinking.DynamicAllowed || !m.Thinking.ZeroAllowed || strings.Join(m.Thinking.Levels, ",") != "medium,max" || m.OutputTokenLimit != 2048 {
		t.Fatal(m)
	}
}
func TestBillingCatalogFailClosed(t *testing.T) {
	for _, body := range []string{`{}`, `{"models":[]}`, `{"models":[{"modelId":" "}]}`, `{"models":[{"modelId":"first"}],"nextToken":"same"}`, `[]`} {
		c := billingClient(t, func(*url.URL, api.HTTPRequest) (int, string) { return 200, body })
		if out, err := c.models(billingAccount()); err == nil || len(out.Models) != 0 {
			t.Fatal(body)
		}
	}
	for _, status := range []int{401, 403, 429, 502} {
		c := billingClient(t, func(*url.URL, api.HTTPRequest) (int, string) { return status, `{"message":"sensitive response"}` })
		_, err := c.models(billingAccount())
		var detail *abi.Error
		if !errors.As(err, &detail) || detail.HTTPStatus != status || strings.Contains(err.Error(), "sensitive") || status == 429 && detail.RetryAfterSeconds != 7 {
			t.Fatal(status, err)
		}
	}
	k := billingAccount()
	k.Disabled = true
	if out, err := (client{}).models(k); err != nil || len(out.Models) > 0 {
		t.Fatal(err)
	}
}
func TestBillingDiscoverIDC(t *testing.T) {
	k := billingAccount()
	k.OAuthProvider = idcID
	calls := 0
	c := billingClient(t, func(u *url.URL, r api.HTTPRequest) (int, string) {
		calls++
		if calls <= 2 {
			if r.Method != "POST" || u.Host != "management.us-east-1.kiro.dev" || u.Path != "/listAvailableProfiles" {
				t.Fatal(u)
			}
			if calls == 1 {
				return 200, `{"profiles":[],"nextToken":"more"}`
			}
			if !strings.Contains(string(r.Body), `"nextToken":"more"`) {
				t.Fatal("no cursor")
			}
			return 200, `{"profiles":[{"arn":"` + billingTestProfile + `"}]}`
		}
		if u.Host != "management.eu-central-1.kiro.dev" || u.Query().Get("profileArn") != billingTestProfile || r.Method != "GET" {
			t.Fatal(u)
		}
		if u.Path == "/getUsageLimits" && u.Query().Get("isEmailRequired") == "true" {
			return 200, `{"userInfo":{"userId":"real-id","email":"example@example.org"}}`
		}
		if u.Path != "/listAvailableModels" {
			t.Fatal(u)
		}
		return 200, `{"models":[{"modelId":"demo"}]}`
	})
	if err := c.discover(&k); err != nil || k.Region != "us-east-1" || k.Profile != billingTestProfile || k.UID != "real-id" || k.Email != "example@example.org" {
		t.Fatal(err)
	}
	if err := c.discover(&k); err != nil || calls != 3 {
		t.Fatal(err, calls)
	}
	if _, err := c.models(k); err != nil || calls != 4 {
		t.Fatal(err, calls)
	}
}
func TestBillingDiscoverySafety(t *testing.T) {
	k := billingAccount()
	c := billingClient(t, func(u *url.URL, r api.HTTPRequest) (int, string) {
		if u.Path != "/getUsageLimits" || u.Query().Has("profileArn") {
			t.Fatal(u)
		}
		return 200, `{"userInfo":{}}`
	})
	if err := c.discover(&k); err != nil || k.Profile != "" || k.Email != "" || k.UID != "" {
		t.Fatal("invented account identity")
	}
	k.OAuthProvider = idcID
	multi := billingClient(t, func(u *url.URL, r api.HTTPRequest) (int, string) {
		if u.Path != "/listAvailableProfiles" {
			t.Fatal("ambiguous profile leaked into identity query")
		}
		if strings.Contains(string(r.Body), "nextToken") {
			return 200, `{"profiles":[{"arn":"` + billingTestProfile + `2"}]}`
		}
		return 200, `{"profiles":[{"arn":"` + billingTestProfile + `"}],"nextToken":"two"}`
	})
	if err := multi.discover(&k); err == nil || k.Profile != "" {
		t.Fatal("ambiguous organization selected")
	}
	if _, err := (client{}).models(k); err == nil {
		t.Fatal("profileless organization")
	}
	k.Profile = "arn:aws:kiro:example.invalid:1:profile/test"
	if _, err := (client{}).quota(k); err == nil {
		t.Fatal("invalid region")
	}
}
