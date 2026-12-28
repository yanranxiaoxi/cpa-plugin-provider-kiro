package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func deviceTestClient(t *testing.T, handle func(string, object) (int, object)) client {
	t.Helper()
	return client{host: func(method string, raw []byte) ([]byte, error) {
		var request api.HTTPRequest
		if method != abi.MethodHostHTTPDo || json.Unmarshal(raw, &request) != nil {
			t.Error("bad device host call")
			return nil, errors.New("unexpected call")
		}
		var data object
		if len(request.Body) > 0 {
			if err := json.Unmarshal(request.Body, &data); err != nil {
				t.Error(err)
			}
		}
		if strings.HasPrefix(request.URL, "https://oidc.") && (request.Method != http.MethodPost || request.Headers.Get("Authorization") != "" || request.Headers.Get("Content-Type") != "application/json") {
			t.Error("unexpected OIDC request headers")
		}
		code, reply := handle(request.URL, data)
		b, _ := json.Marshal(reply)
		return json.Marshal(object{"ok": true, "result": api.HTTPResponse{StatusCode: code, Body: b}})
	}}
}

func TestDeviceTrustedURLs(t *testing.T) {
	for _, v := range []string{"https://d-1234567890.awsapps.com/start", "https://example.awsapps.com/start/"} {
		if !validStartURL(v) {
			t.Fatal("expected valid start URL")
		}
	}
	for _, v := range []string{"", "https://awsapps.com/start", "http://evil.awsapps.com/start", "https://a.b.awsapps.com/start", "https://a.awsapps.com:443/start", "https://a.awsapps.com/start?x=1", "https://a.awsapps.com/start#evil", "https://user@a.awsapps.com/start", "https://a.awsapps.com/%73tart", "https://a.awsapps.com.evil.test/start"} {
		if validStartURL(v) {
			t.Fatal("accepted invalid start URL", v)
		}
	}
	for _, v := range []string{"https://evil.example/", "https://a.signin.aws.evil.test/", "https://us-east-1.signin.aws:8080/", "https://other.awsapps.com/start", "https://a@us-east-1.signin.aws/", "http://view.awsapps.com/start", "https://s3.amazonaws.com/"} {
		if validDeviceURL(v, "us-east-1", awsBuilderURL) {
			t.Fatal("accepted invalid verification URL", v)
		}
	}
	s := newService(nil)
	defer s.Close()
	for _, cfg := range []config{{}, {Region: "us-east-1"}, {StartURL: awsBuilderURL, Region: "us-east-1"}, {StartURL: "https://company.awsapps.com/start", Region: "us-east-1.evil.test"}} {
		s.cfg = cfg
		if _, e := s.start(client{}, api.AuthLoginStartRequest{Provider: idcID}); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
}

func TestDeviceLoginFlow(t *testing.T) {
	for _, entry := range []string{builderID, idcID} {
		t.Run(entry, func(t *testing.T) {
			s := newService(nil)
			defer s.Close()
			s.cfg = config{Region: "eu-central-1", StartURL: "https://company.awsapps.com/start/"}
			region, start := "us-east-1", awsBuilderURL
			if entry == idcID {
				region, start = "eu-central-1", "https://company.awsapps.com/start"
			}
			verification := "https://" + region + ".signin.aws/platform/login?user_code=TEST-CODE"
			calls := 0
			c := deviceTestClient(t, func(target string, p object) (int, object) {
				switch strings.TrimPrefix(target, "https://oidc."+region+".amazonaws.com") {
				case "/client/register":
					if p["clientName"] != "CPA Kiro Provider" || p["clientType"] != "public" || (p["issuerUrl"] != nil) != (entry == builderID) {
						t.Error("invalid registration")
					}
					return 200, object{"clientId": "test-client", "clientSecret": "fake-secret", "clientSecretExpiresAt": time.Now().Unix() + 7200}
				case "/device_authorization":
					if p["startUrl"] != start || p["clientId"] != "test-client" || p["clientSecret"] != "fake-secret" {
						t.Error("wrong device request")
					}
					return 200, object{"verificationUriComplete": verification, "userCode": "TEST-CODE", "deviceCode": "opaque-device", "expiresIn": 600, "interval": 3}
				case "/token":
					calls++
					if p["grantType"] != awsDeviceGrant || p["deviceCode"] != "opaque-device" {
						t.Error("bad device exchange")
					}
					if calls == 1 {
						return 400, object{"error": "authorization_pending"}
					}
					if calls == 2 {
						return 400, object{"error": "slow_down"}
					}
					return 200, object{"accessToken": "fake-access", "refreshToken": "fake-refresh", "expiresIn": 3600}
				default:
					if strings.Contains(target, "listAvailableProfiles") {
						return 200, object{"profiles": []object{{"arn": "arn:aws:codewhisperer:eu-central-1:123456789012:profile/demo"}}}
					}
					if strings.Contains(target, "getUsageLimits") {
						return 200, object{"userInfo": object{"userId": "demo", "email": "demo@example.org"}, "usageBreakdownList": []object{{"resourceType": "CREDIT", "usageLimit": 100, "currentUsage": 3}}}
					}
					t.Error("unexpected device network request")
					return 500, nil
				}
			})
			l, err := s.start(c, api.AuthLoginStartRequest{Provider: entry})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(l)
			if l.Provider != entry || l.State == "" || l.URL != verification || l.Metadata["user_code"] != "TEST-CODE" || strings.Contains(string(raw), "fake-secret") || strings.Contains(string(raw), "opaque-device") {
				t.Fatal("bad public login data")
			}
			req := api.AuthLoginPollRequest{Provider: entry, State: l.State}
			poll := func(want api.AuthLoginStatus) api.AuthLoginPollResponse {
				r, e := s.poll(c, req)
				if e != nil || r.Status != want {
					t.Fatal(r.Status, r.Message, e)
				}
				return r
			}
			poll(api.AuthLoginStatusPending)
			if calls != 0 {
				t.Fatal("polled too early")
			}
			for _, seconds := range []int{3, 8} {
				s.mu.Lock()
				s.logins[l.State].next = time.Time{}
				s.mu.Unlock()
				poll(api.AuthLoginStatusPending)
				s.mu.Lock()
				delay := s.logins[l.State].interval
				s.mu.Unlock()
				if delay != time.Duration(seconds)*time.Second {
					t.Fatal("incorrect poll interval")
				}
				poll(api.AuthLoginStatusPending)
			}
			s.mu.Lock()
			s.logins[l.State].next = time.Time{}
			s.mu.Unlock()
			out := poll(api.AuthLoginStatusSuccess)
			k, e := parse(out.Auth.StorageJSON)
			if e != nil || k.Refresh != "fake-refresh" || k.Access != "fake-access" || k.OAuthProvider != entry || k.Region != region || k.ClientExpires == 0 || out.Auth.Metadata["refresh_token"] != k.Refresh || out.Auth.Attributes["refresh_interval"] == "" {
				t.Fatal("invalid persisted device credentials")
			}
			poll(api.AuthLoginStatusError)
			if calls != 3 {
				t.Fatal("unexpected token calls", calls)
			}
		})
	}
}

func TestDevicePollFailureAndConcurrentClaim(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	d := &deviceLogin{entry: builderID, region: "us-east-1", until: time.Now().Add(time.Minute), interval: time.Second}
	s.logins["x"] = d
	req := api.AuthLoginPollRequest{Provider: builderID, State: "x"}
	wrong := req
	wrong.Provider = idcID
	if r, _ := s.poll(client{}, wrong); r.Status != api.AuthLoginStatusError {
		t.Fatal("provider mismatch")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	out := make(chan api.AuthLoginPollResponse, 1)
	c := deviceTestClient(t, func(_ string, _ object) (int, object) {
		close(entered)
		<-release
		return 400, object{"error": "access_denied", "error_description": "private-text"}
	})
	go func() { r, _ := s.poll(c, req); out <- r }()
	<-entered
	if r, _ := s.poll(client{}, req); r.Status != api.AuthLoginStatusPending {
		t.Error("duplicate claimant")
	}
	close(release)
	r := <-out
	if r.Status != api.AuthLoginStatusError || strings.Contains(r.Message, "private-text") {
		t.Fatal("denial or redaction failure")
	}
	s.mu.Lock()
	d.until = time.Now().Add(-time.Minute)
	s.logins["x"] = d
	s.mu.Unlock()
	if r, _ := s.poll(client{}, req); r.Status != api.AuthLoginStatusError {
		t.Fatal("accepted expired login")
	}
}

func TestDeviceRenewal(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	var calls atomic.Int32
	c := deviceTestClient(t, func(target string, p object) (int, object) {
		if target != "https://oidc.eu-central-1.amazonaws.com/token" || p["clientId"] != "cid" || p["clientSecret"] != "fake-secret" || p["grantType"] != "refresh_token" {
			t.Error("wrong renewal request")
		}
		calls.Add(1)
		if p["refreshToken"] == "r0" {
			return 200, object{"accessToken": "a1", "refreshToken": "r1", "expiresIn": 3600}
		}
		if p["refreshToken"] != "r1" {
			t.Fatal("stale refresh token")
		}
		return 200, object{"accessToken": "a2", "expiresIn": 3600}
	})
	k := credential{Type: provider, OAuthProvider: idcID, AuthKind: "oauth", UID: "demo", Region: "eu-central-1", Access: "a0", Refresh: "r0", ClientID: "cid", ClientSecret: "fake-secret", ClientExpires: time.Now().Unix() + 7200, Profile: "arn:aws:codewhisperer:eu-central-1:123456789012:profile/demo", Note: "kept"}
	raw, _ := json.Marshal(k)
	var doc object
	_ = json.Unmarshal(raw, &doc)
	doc["priority"] = 8
	doc["model_aliases"] = []object{{"name": "demo", "alias": "alias"}}
	raw, _ = json.Marshal(doc)
	req := api.AuthRefreshRequest{AuthID: "account", AuthProvider: provider, StorageJSON: raw}
	var wg sync.WaitGroup
	answers := make(chan []byte, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, e := s.refresh(c, req)
			if e != nil || resp.Auth.ID != "account" || resp.NextRefreshAfter.IsZero() || resp.Auth.Metadata["refresh_token"] != "r1" {
				t.Error("invalid first refresh")
			}
			answers <- resp.Auth.StorageJSON
		}()
	}
	wg.Wait()
	close(answers)
	if calls.Load() != 1 {
		t.Fatal("duplicate token rotation")
	}
	req.StorageJSON = <-answers
	resp, e := s.refresh(c, req)
	if e != nil {
		t.Fatal(e)
	}
	if json.Unmarshal(resp.Auth.StorageJSON, &doc) != nil || doc["priority"] != float64(8) || doc["note"] != "kept" || doc["model_aliases"] == nil || doc["access_token"] != "a2" || doc["refresh_token"] != "r1" || calls.Load() != 2 {
		t.Fatal("lost management fields or fallback token")
	}
	k.ClientExpires = 1
	req.StorageJSON, _ = json.Marshal(k)
	if _, err := s.refresh(client{}, req); err == nil {
		t.Fatal("expired client accepted")
	}
}

func TestDeviceProfileFallback(t *testing.T) {
	for _, entry := range []string{builderID, idcID} {
		s := newService(nil)
		defer s.Close()
		s.logins["pending"] = &deviceLogin{entry: entry, region: "us-east-1", id: "client", secret: "demo", until: time.Now().Add(time.Minute)}
		c := deviceTestClient(t, func(target string, _ object) (int, object) {
			if strings.HasSuffix(target, "/token") {
				return 200, object{"accessToken": "demo", "refreshToken": "rt", "expiresIn": 3600}
			}
			return 403, object{"message": "secret detail"}
		})
		res, e := s.poll(c, api.AuthLoginPollRequest{State: "pending", Provider: entry})
		if e != nil {
			t.Fatal(e)
		}
		if entry == idcID {
			if res.Status != api.AuthLoginStatusError || len(res.Auth.StorageJSON) != 0 {
				t.Error("missing organization profile accepted")
			}
			continue
		}
		k, e := parse(res.Auth.StorageJSON)
		if e != nil || k.UID != "" || k.Email != "" || k.LocalID == "" || k.auth(res.Auth.StorageJSON, "").ID != res.Auth.ID {
			t.Error("unstable local ID or fabricated user info")
		}
	}
}
