package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const provider = "kiro"
const builderID = provider
const idcID = "kiro-idc"
const pluginID = "provider-kiro"

//go:embed assets/logo.png
var artwork []byte

//go:embed assets/oauth.png
var oauthArt []byte
var oauthLogo = "data:image/png;base64," + base64.StdEncoding.EncodeToString(oauthArt)
var logo = "data:image/png;base64," + base64.StdEncoding.EncodeToString(artwork)

type object = map[string]any
type hostFunc func(string, []byte) ([]byte, error)
type client struct {
	host     hostFunc
	callback string
}
type config struct {
	StartURL string `yaml:"idc_start_url"`
	Region   string `yaml:"idc_region"`
}
type service struct {
	host      hostFunc
	mu        sync.Mutex
	logins    map[string]*deviceLogin
	refreshes map[[32]byte]*deviceRefresh
	cfg       config
}

func newService(h hostFunc) *service { return &service{host: h, logins: make(map[string]*deviceLogin)} }
func (s *service) Close()            { s.mu.Lock(); defer s.mu.Unlock(); clear(s.logins); clear(s.refreshes) }
func (c client) call(method string, in object, out any) error {
	raw, e := json.Marshal(in)
	if e != nil {
		return e
	}
	b, e := c.host(method, raw)
	var r abi.Envelope
	if e != nil || json.Unmarshal(b, &r) != nil || !r.OK {
		return errors.New("CPA 主机请求失败：" + method)
	}
	if out != nil && json.Unmarshal(r.Result, out) != nil {
		return errors.New("CPA 主机响应无效")
	}
	return nil
}
func (c client) request(method, target string, h http.Header, body []byte) object {
	return object{"host_callback_id": c.callback, "method": method, "url": target, "headers": h, "body": body}
}
func (c client) http(method, target string, h http.Header, body []byte) (api.HTTPResponse, error) {
	var r api.HTTPResponse
	err := c.call(abi.MethodHostHTTPDo, c.request(method, target, h, body), &r)
	return r, err
}

type credential struct {
	Type          string `json:"type"`
	AuthKind      string `json:"auth_kind"`
	OAuthProvider string `json:"oauth_provider"`
	Access        string `json:"access_token"`
	Refresh       string `json:"refresh_token"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	Region        string `json:"region"`
	Profile       string `json:"profile_arn,omitempty"`
	UID           string `json:"uid,omitempty"`
	LocalID       string `json:"local_id,omitempty"`
	Email         string `json:"email,omitempty"`
	Note          string `json:"note,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	Proxy         string `json:"proxy_url,omitempty"`
	Expires       int64  `json:"expires_at"`
	ClientExpires int64  `json:"client_expires_at,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

var regionRE = regexp.MustCompile(`^(us|eu|ap|ca|sa|me|af|il|mx)-(central|north|south|east|west|northeast|southeast|northwest|southwest)-[1-9]$`)

func validRegion(r string) bool { return regionRE.MatchString(r) }
func parse(raw []byte) (credential, error) {
	var k credential
	if json.Unmarshal(raw, &k) != nil || k.Type != provider || k.AuthKind != "oauth" || (k.OAuthProvider != builderID && k.OAuthProvider != idcID) || !validRegion(k.Region) || k.Access == "" || k.Refresh == "" || k.ClientID == "" || k.ClientSecret == "" || (k.UID == "" && k.Email == "" && k.LocalID == "") || strings.ContainsAny(k.Access, "\r\n \t") {
		return credential{}, errors.New("Kiro 认证文件不完整，请重新授权")
	}
	return k, nil
}
func (k credential) endpoint() string { return "https://q." + k.Region + ".amazonaws.com" }
func (k credential) headers() http.Header {
	return http.Header{"User-Agent": {pluginID + "/" + version}, "Authorization": {"Bearer " + k.Access}, "Content-Type": {"application/json"}, "Accept": {"application/json"}}
}
func (k credential) auth(raw []byte, name string) api.AuthData {
	uid := k.LocalID
	if uid == "" {
		uid = k.UID
	}
	if uid == "" {
		uid = strings.ToLower(k.Email)
	}
	hash := sha256.Sum256([]byte(k.OAuthProvider + "\x00" + k.Region + "\x00" + uid + "\x00" + k.Profile))
	id := fmt.Sprintf("kiro-%x", hash[:12])
	if name == "" {
		name = id + ".json"
	}
	label := k.Email
	if label == "" {
		label = "Kiro · " + id[len(id)-6:]
	}
	a := api.AuthData{Provider: provider, ID: id, FileName: name, Label: label, StorageJSON: raw, ProxyURL: k.Proxy, Prefix: k.Prefix, Disabled: k.Disabled, Metadata: object{"note": k.Note, "auth_kind": "oauth", "oauth_provider": k.OAuthProvider, "email": k.Email, "refresh_token": k.Refresh, "access_token": k.Access}, Attributes: map[string]string{"auth_provider": provider}}
	var saved object
	if json.Unmarshal(raw, &saved) == nil {
		for _, field := range []string{"priority", "weight", "prefix", "proxy_url", "headers", "excluded_models", "model_aliases", "disable_cooling", "request_retry", "websockets", "using_api", "disabled"} {
			if v, ok := saved[field]; ok {
				a.Metadata[field] = v
			}
		}
	}
	a.Metadata["type"] = provider
	if k.Expires > 0 {
		a.Metadata["expired"] = time.Unix(k.Expires, 0).UTC().Format(time.RFC3339)
	}
	if !k.Disabled && k.Refresh != "" {
		now := time.Now()
		ttl := time.Unix(k.Expires, 0).Sub(now)
		if k.Expires == 0 {
			ttl = time.Hour
		}
		if k.ClientExpires > 0 {
			ttl = min(ttl, time.Unix(k.ClientExpires, 0).Sub(now))
		}
		delay := max(time.Second, ttl/2)
		a.NextRefreshAfter = now.Add(max(delay, ttl-5*time.Minute))
		a.Attributes["refresh_interval"] = delay.String()
	}
	return a
}
func (s *service) Call(method string, raw []byte) []byte {
	result, err := s.dispatch(method, raw)
	if err != nil {
		var e *abi.Error
		if !errors.As(err, &e) {
			return failure("kiro_error", err.Error())
		}
		b, _ := json.Marshal(abi.Envelope{Error: e})
		return b
	}
	b, err := json.Marshal(object{"ok": true, "result": result})
	if err != nil {
		return failure("encode", "invalid response")
	}
	return b
}
func (s *service) dispatch(method string, raw []byte) (any, error) {
	var meta struct {
		Callback string `json:"host_callback_id"`
		Stream   string `json:"stream_id"`
		Config   []byte `json:"config_yaml"`
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if json.Unmarshal(raw, &meta) != nil {
		return nil, errors.New("invalid RPC")
	}
	c := client{s.host, meta.Callback}
	switch method {
	case abi.MethodPluginRegister, abi.MethodPluginReconfigure:
		var cfg config
		if yaml.Unmarshal(meta.Config, &cfg) != nil || (cfg.Region != "" && !validRegion(cfg.Region)) || (cfg.StartURL != "" && (!validStartURL(cfg.StartURL) || cfg.Region == "")) {
			return nil, errors.New("请检查 idc_start_url 和 idc_region")
		}
		s.mu.Lock()
		s.cfg = cfg
		s.mu.Unlock()
		return object{"schema_version": abi.SchemaVersion, "metadata": api.Metadata{Name: "CPA Kiro Provider", Version: version, Author: "XiaoXi", Logo: logo, GitHubRepository: "https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-kiro", ConfigFields: []api.ConfigField{{Name: "idc_start_url", Type: api.ConfigFieldTypeString, Description: "IAM Identity Center start URL"}, {Name: "idc_region", Type: api.ConfigFieldTypeString, Description: "IAM Identity Center AWS region"}}}, "capabilities": object{"auth_provider": true, "model_provider": true, "quota_provider": true, "executor": true, "executor_model_scope": "oauth", "executor_input_formats": []string{"claude"}, "executor_output_formats": []string{"claude"}}}, nil
	case abi.MethodPluginQuiesce:
		return object{"quiesced": true}, nil
	case abi.MethodPluginShutdown:
		s.Close()
		return object{}, nil
	case abi.MethodAuthIdentifier:
		return object{"identifier": provider, "identifiers": []string{builderID, idcID}, "credential_providers": []string{provider}, "entries": []api.AuthProviderEntry{{Identifier: builderID, Name: "Kiro (Builder ID)", Logo: oauthLogo}, {Identifier: idcID, Name: "Kiro (IAM Identity Center)", Logo: oauthLogo}}}, nil
	case abi.MethodQuotaIdentifier, abi.MethodExecutorIdentifier:
		return object{"identifier": provider}, nil
	case abi.MethodAuthLoginStart:
		var r api.AuthLoginStartRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return s.start(c, r)
	case abi.MethodAuthLoginPoll:
		var r api.AuthLoginPollRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return s.poll(c, r)
	case abi.MethodAuthParse:
		var r api.AuthParseRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, e := parse(r.RawJSON)
		if e != nil || (r.Provider != "" && r.Provider != provider && r.Provider != k.OAuthProvider) {
			return api.AuthParseResponse{}, nil
		}
		return api.AuthParseResponse{Handled: true, Auth: k.auth(r.RawJSON, r.FileName)}, nil
	case abi.MethodAuthRefresh:
		var r api.AuthRefreshRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return s.refresh(c, r)
	case abi.MethodModelStatic:
		return api.ModelResponse{Provider: provider, Models: []api.ModelInfo{}}, nil
	case abi.MethodModelForAuth:
		var r api.AuthModelRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, e := parse(r.StorageJSON)
		if e != nil || k.Disabled || r.AuthProvider != "" && r.AuthProvider != provider {
			return api.ModelResponse{}, nil
		}
		return c.models(k)
	case abi.MethodQuotaDescribe:
		return api.QuotaDescribeResponse{DisplayName: "Kiro", SupportedProviders: []string{provider}}, nil
	case abi.MethodQuotaFetch:
		var r api.QuotaFetchRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, e := parse(r.StorageJSON)
		if e != nil || k.Disabled || (r.Provider != "" && r.Provider != provider) {
			return nil, errors.New("Kiro 凭据不可用")
		}
		return c.quota(k)
	case abi.MethodExecutorExecute, abi.MethodExecutorExecuteStream:
		var r api.ExecutorRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return c.execute(r, meta.Stream, method == abi.MethodExecutorExecuteStream)
	}
	return nil, abi.NewError("unsupported_method", "unsupported Kiro method", 501)
}
