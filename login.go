package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	awsDeviceGrant   = "urn:ietf:params:oauth:grant-type:device_code"
	awsBuilderURL    = "https://view.awsapps.com/start"
	awsBuilderIssuer = "https://identitycenter.amazonaws.com/ssoins-722374e8c3c8e6c6"
)

var awsPortalHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.awsapps\.com$`)

func validStartURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && awsPortalHost.MatchString(strings.ToLower(u.Host)) && !strings.ContainsAny(raw, "?#") && (u.EscapedPath() == "/start" || u.EscapedPath() == "/start/")
}

func validDeviceURL(raw, region, start string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || len(raw) > 4096 {
		return false
	}
	portal, err := url.Parse(start)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "device.sso." + region + ".amazonaws.com", region + ".signin.aws", "oidc." + region + ".amazonaws.com", strings.ToLower(portal.Host):
		return true
	}
	return false
}

type deviceLogin struct {
	entry, region, id, secret, code string
	clientExpires                   int64
	until, next                     time.Time
	interval                        time.Duration
	busy                            bool
}

type awsTokens struct {
	Access  string `json:"accessToken"`
	Refresh string `json:"refreshToken"`
	TTL     int64  `json:"expiresIn"`
	Profile string `json:"profileArn"`
}

// Never include response bodies or transport errors in management messages.
func awsPost(c client, region, path string, data object, out any) (string, error) {
	if !validRegion(region) {
		return "", errors.New("AWS 区域无效")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return "", errors.New("无法编码 AWS 授权请求")
	}
	headers := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}, "User-Agent": {"CPA-Kiro-Provider"}}
	res, err := c.http(http.MethodPost, "https://oidc."+region+".amazonaws.com"+path, headers, raw)
	if err != nil || res.StatusCode >= 500 || res.StatusCode == 408 {
		e := abi.NewError("kiro_oidc", "AWS 授权服务连接失败，请稍后重试", 502)
		e.Retryable = true
		return "temporary", e
	}
	var status struct {
		Error string `json:"error"`
	}
	if res.StatusCode == 429 {
		return "slow_down", abi.NewError("rate_limit", "AWS 授权请求过于频繁，请稍后重试", 429)
	}
	if len(res.Body) > 1<<20 || json.Unmarshal(res.Body, &status) != nil {
		return "", abi.NewError("kiro_oidc", "AWS 授权响应格式异常", 502)
	}
	if res.StatusCode != 200 || status.Error != "" {
		switch status.Error {
		case "invalid_grant", "expired_token", "invalid_client", "unauthorized_client", "access_denied":
			return status.Error, abi.NewError("reauth_required", "AWS 授权已失效或被拒绝，请重新授权", 401)
		case "invalid_scope":
			return status.Error, abi.NewError("kiro_scope", "AWS 未允许所需的授权范围，请确认组织授权", 403)
		case "slow_down", "authorization_pending":
			return status.Error, errors.New("请等待 AWS 授权")
		case "temporarily_unavailable", "server_error":
			return "temporary", abi.NewError("kiro_oidc", "AWS 授权服务暂时不可用", 503)
		}
		return "", abi.NewError("kiro_oidc", "AWS 授权请求失败，请检查区域和账户权限", 502)
	}
	if json.Unmarshal(res.Body, out) != nil {
		return "", abi.NewError("kiro_oidc", "AWS 授权响应字段异常", 502)
	}
	return "", nil
}

func (s *service) start(c client, r api.AuthLoginStartRequest) (api.AuthLoginStartResponse, error) {
	var zero api.AuthLoginStartResponse
	entry := r.Provider
	if entry == "" {
		entry = builderID
	}
	region, start := "us-east-1", awsBuilderURL
	s.mu.Lock()
	switch entry {
	case builderID:
	case idcID:
		region = strings.TrimSpace(s.cfg.Region)
		start = strings.TrimSpace(s.cfg.StartURL)
		if !validRegion(region) || !validStartURL(start) || strings.EqualFold(strings.TrimSuffix(start, "/"), awsBuilderURL) {
			s.mu.Unlock()
			return zero, abi.NewError("invalid_config", "请先配置 IAM Identity Center 的 AWS 区域与组织 Start URL（https://<目录>.awsapps.com/start）", 400)
		}
		start = strings.TrimSuffix(start, "/")
	default:
		s.mu.Unlock()
		return zero, errors.New("不支持的 Kiro 登录方式")
	}
	if s.logins == nil {
		s.logins = make(map[string]*deviceLogin)
	}
	if len(s.logins) >= 32 {
		s.mu.Unlock()
		return zero, errors.New("待授权会话过多，请稍后再试")
	}
	state := "kiro-" + rand.Text()
	d := &deviceLogin{entry: entry, region: region, busy: true, until: time.Now().Add(15 * time.Minute)}
	s.logins[state] = d
	s.mu.Unlock()
	success := false
	defer func() {
		if !success {
			s.mu.Lock()
			delete(s.logins, state)
			s.mu.Unlock()
		}
	}()
	registration := object{"clientName": "CPA Kiro Provider", "clientType": "public", "grantTypes": []string{awsDeviceGrant, "refresh_token"}, "scopes": []string{"codewhisperer:completions", "codewhisperer:analysis", "codewhisperer:conversations"}}
	if entry == builderID {
		registration["issuerUrl"] = awsBuilderIssuer
	}
	var reg struct {
		ID      string `json:"clientId"`
		Secret  string `json:"clientSecret"`
		Expires int64  `json:"clientSecretExpiresAt"`
	}
	if _, e := awsPost(c, region, "/client/register", registration, &reg); e != nil {
		return zero, e
	}
	if reg.ID == "" || reg.Secret == "" || (reg.Expires != 0 && reg.Expires <= time.Now().Unix()) {
		return zero, errors.New("AWS 应用注册响应无效")
	}
	var result struct {
		DeviceCode, UserCode, VerificationURI, VerificationURIComplete string
		ExpiresIn, Interval                                            int64
	}
	if _, e := awsPost(c, region, "/device_authorization", object{"clientId": reg.ID, "clientSecret": reg.Secret, "startUrl": start}, &result); e != nil {
		return zero, e
	}
	link := result.VerificationURIComplete
	if link == "" {
		link = result.VerificationURI
	}
	if !validDeviceURL(link, region, start) || result.DeviceCode == "" || result.UserCode == "" || result.ExpiresIn <= 0 || result.ExpiresIn > 86400 || result.Interval < 0 || result.Interval > result.ExpiresIn {
		return zero, errors.New("AWS 设备授权响应无效，请重新登录")
	}
	if result.Interval == 0 {
		result.Interval = 5
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logins[state] != d {
		return zero, errors.New("登录已取消")
	}
	now := time.Now()
	d.id = reg.ID
	d.secret = reg.Secret
	d.clientExpires = reg.Expires
	d.code = result.DeviceCode
	d.interval = time.Duration(result.Interval) * time.Second
	d.next = now.Add(d.interval)
	d.until = now.Add(time.Duration(min(result.ExpiresIn, 900)) * time.Second)
	d.busy = false
	if reg.Expires > 0 && time.Unix(reg.Expires, 0).Before(d.until) {
		d.until = time.Unix(reg.Expires, 0)
	}
	time.AfterFunc(time.Until(d.until), func() { s.mu.Lock(); delete(s.logins, state); s.mu.Unlock() })
	success = true
	return api.AuthLoginStartResponse{Provider: entry, URL: link, State: state, ExpiresAt: d.until, Metadata: object{"user_code": result.UserCode, "verification_uri": link}}, nil
}

func (t awsTokens) valid() bool {
	return strings.TrimSpace(t.Access) != "" && !strings.ContainsAny(t.Access, " \t\r\n") && t.TTL > 0 && t.TTL <= 86400
}

func (s *service) poll(c client, r api.AuthLoginPollRequest) (api.AuthLoginPollResponse, error) {
	pending := api.AuthLoginPollResponse{Status: api.AuthLoginStatusPending}
	failed := api.AuthLoginPollResponse{Status: api.AuthLoginStatusError, Message: "Kiro 设备授权已过期或登录方式不匹配，请重新登录"}
	s.mu.Lock()
	d := s.logins[r.State]
	if d == nil || (r.Provider != "" && r.Provider != d.entry) {
		s.mu.Unlock()
		return failed, nil
	}
	if !time.Now().Before(d.until) {
		delete(s.logins, r.State)
		s.mu.Unlock()
		return failed, nil
	}
	if d.busy || time.Now().Before(d.next) {
		s.mu.Unlock()
		return pending, nil
	}
	d.busy = true
	s.mu.Unlock()
	var tok awsTokens
	status, err := awsPost(c, d.region, "/token", object{"clientId": d.id, "clientSecret": d.secret, "grantType": awsDeviceGrant, "deviceCode": d.code}, &tok)
	s.mu.Lock()
	if s.logins[r.State] != d || !time.Now().Before(d.until) {
		delete(s.logins, r.State)
		s.mu.Unlock()
		return failed, nil
	}
	if status == "authorization_pending" || status == "slow_down" || status == "temporary" {
		if status == "slow_down" {
			d.interval += 5 * time.Second
		}
		if status == "temporary" {
			d.interval = max(d.interval, min(d.interval*2, time.Minute))
		}
		d.next = time.Now().Add(d.interval)
		d.busy = false
		s.mu.Unlock()
		return pending, nil
	}
	s.mu.Unlock()
	// Keep the claim while discovering account metadata: concurrent polls
	// must see pending, not a missing state that would abort CPA's login.
	defer func() {
		s.mu.Lock()
		delete(s.logins, r.State)
		s.mu.Unlock()
	}()
	if err != nil {
		failed.Message = err.Error()
		return failed, nil
	}
	if !tok.valid() || strings.TrimSpace(tok.Refresh) == "" {
		failed.Message = "AWS 未返回有效的可续期凭据，请重新登录"
		return failed, nil
	}
	k := credential{Type: provider, AuthKind: "oauth", OAuthProvider: d.entry, ClientID: d.id, ClientSecret: d.secret, ClientExpires: d.clientExpires, Region: d.region, Access: tok.Access, Refresh: tok.Refresh, Expires: time.Now().Unix() + tok.TTL, Profile: tok.Profile}
	if k.Profile != "" {
		if _, err := profilePlane(k.Profile); err != nil {
			failed.Message = "AWS 返回的 Kiro Profile 不可用，请检查账号及区域"
			return failed, nil
		}
	}
	// Identity lookup may require separate permissions. Discovery still sets
	// a valid organization profile before that optional lookup.
	_ = c.discover(&k)
	s.mu.Lock()
	active := s.logins[r.State] == d && time.Now().Before(d.until)
	s.mu.Unlock()
	if !active {
		return failed, nil
	}
	if k.Profile == "" && d.entry == idcID {
		failed.Message = "无法获取组织的 Kiro Profile，请确认授权和区域"
		return failed, nil
	}
	if k.UID == "" && k.Email == "" {
		k.LocalID = rand.Text()
	}
	raw, _ := json.Marshal(k)
	if _, err := parse(raw); err != nil {
		failed.Message = "AWS 授权信息不完整，请重新登录"
		return failed, nil
	}
	return api.AuthLoginPollResponse{Status: api.AuthLoginStatusSuccess, Auth: k.auth(raw, "")}, nil
}

// Only the token exchange is shared. Each caller merges its own metadata and
// original JSON, keeping file-specific fields separate even on concurrent RPCs.
type deviceRefresh struct {
	done    chan struct{}
	tok     awsTokens
	expires int64
	err     error
}

func (s *service) rotateDevice(c client, k credential) *deviceRefresh {
	raw, _ := json.Marshal([]string{k.Region, k.ClientID, k.ClientSecret, k.Refresh, k.Access})
	key := sha256.Sum256(raw)
	s.mu.Lock()
	if s.refreshes == nil {
		s.refreshes = make(map[[32]byte]*deviceRefresh)
	}
	if f := s.refreshes[key]; f != nil {
		s.mu.Unlock()
		<-f.done
		return f
	}
	f := &deviceRefresh{done: make(chan struct{})}
	s.refreshes[key] = f
	s.mu.Unlock()
	_, f.err = awsPost(c, k.Region, "/token", object{"grantType": "refresh_token", "refreshToken": k.Refresh, "clientId": k.ClientID, "clientSecret": k.ClientSecret}, &f.tok)
	if f.err == nil && !f.tok.valid() {
		f.err = abi.NewError("kiro_oidc", "AWS 续期返回无效凭据", 502)
	}
	f.expires = time.Now().Unix() + f.tok.TTL
	remove := func() {
		s.mu.Lock()
		if s.refreshes[key] == f {
			delete(s.refreshes, key)
		}
		s.mu.Unlock()
	}
	close(f.done)
	if f.err != nil || (f.tok.Access == k.Access && (f.tok.Refresh == "" || f.tok.Refresh == k.Refresh)) {
		remove()
	} else {
		time.AfterFunc(min(30*time.Second, time.Duration(f.tok.TTL)*time.Second/2), remove)
	}
	return f
}

func (s *service) refresh(c client, r api.AuthRefreshRequest) (api.AuthRefreshResponse, error) {
	var zero api.AuthRefreshResponse
	k, err := parse(r.StorageJSON)
	if err != nil || k.Disabled || !validRegion(k.Region) || (k.OAuthProvider == idcID && k.Profile == "") || (r.AuthProvider != "" && r.AuthProvider != provider && r.AuthProvider != k.OAuthProvider) {
		return zero, errors.New("Kiro 凭据已禁用、不匹配或格式无效")
	}
	if k.ClientExpires > 0 && k.ClientExpires <= time.Now().Unix() {
		return zero, abi.NewError("reauth_required", "AWS 应用注册已过期，请重新登录", 401)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(r.StorageJSON, &doc) != nil || doc == nil {
		return zero, errors.New("Kiro 认证文件格式无效")
	}
	f := s.rotateDevice(c, k)
	if f.err != nil {
		return zero, f.err
	}
	k.Access = f.tok.Access
	k.Expires = f.expires
	if strings.TrimSpace(f.tok.Refresh) != "" {
		k.Refresh = f.tok.Refresh
	}
	for field, value := range (object{"access_token": k.Access, "refresh_token": k.Refresh, "expires_at": k.Expires}) {
		doc[field], _ = json.Marshal(value)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return zero, errors.New("Kiro 认证文件更新失败")
	}
	a := k.auth(raw, "")
	a.FileName = ""
	if r.AuthID != "" {
		a.ID = r.AuthID
	}
	return api.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}, nil
}
