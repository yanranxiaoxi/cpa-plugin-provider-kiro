package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	codec "gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-kiro/internal/codec"
)

func (c client) execute(r api.ExecutorRequest, streamID string, stream bool) (any, error) {
	k, err := parse(r.StorageJSON)
	if err != nil || k.Disabled || r.AuthProvider != "" && r.AuthProvider != provider {
		return nil, abi.NewError("invalid_auth", "Kiro 凭据无效或已禁用", 401)
	}
	if stream && streamID == "" {
		return nil, errors.New("缺少 CPA 流标识")
	}
	region := k.Region
	if k.Profile != "" {
		if _, err = profilePlane(k.Profile); err != nil {
			return nil, err
		}
		region = strings.SplitN(k.Profile, ":", 6)[3]
	} else if k.OAuthProvider == idcID {
		return nil, errors.New("组织账号缺少 Kiro 档案")
	}
	conv, body, err := codec.Prepare(r, k.Profile, stream)
	if err != nil {
		return nil, abi.NewError("invalid_request", err.Error(), 400)
	}
	h := k.headers()
	h.Set("Accept", "application/vnd.amazon.eventstream")
	req := c.request("POST", "https://runtime."+region+".kiro.dev/generateAssistantResponse", h, body)
	var res struct {
		Status  int    `json:"status_code"`
		Stream  string `json:"stream_id"`
		Headers http.Header
	}
	if err := c.call(abi.MethodHostHTTPDoStream, req, &res); err != nil {
		return nil, err
	}
	src := object{"stream_id": res.Stream}
	if res.Status != 200 {
		if res.Stream != "" {
			_ = c.call(abi.MethodHostHTTPStreamClose, src, nil)
		}
		kind := map[int]string{400: "invalid_request", 401: "invalid_credential", 402: "credential_quota", 403: "forbidden", 429: "rate_limit"}[res.Status]
		if kind == "" {
			kind = "upstream_error"
			res.Status = 502
		}
		e := abi.NewError(kind, "Kiro: HTTP "+strconv.Itoa(res.Status), res.Status)
		e.Retryable = res.Status == 429 || res.Status >= 500
		if n, _ := strconv.Atoi(res.Headers.Get("Retry-After")); n > 0 {
			e.RetryAfterSeconds = n
		}
		return nil, e
	}
	if res.Stream == "" {
		return nil, errors.New("未获得 Kiro 上游流")
	}
	pump := func() (api.ExecutorResponse, error) {
		defer c.call(abi.MethodHostHTTPStreamClose, src, nil)
		emit := func(b []byte, m []api.UsageMeasurement) error {
			return c.call(abi.MethodHostStreamEmit, object{"stream_id": streamID, "payload": b, "usage_measurements": m}, nil)
		}
		for {
			var chunk struct {
				Payload []byte
				Done    bool
				Error   string
			}
			if err := c.call(abi.MethodHostHTTPStreamRead, src, &chunk); err != nil || chunk.Error != "" {
				return api.ExecutorResponse{}, errors.New("Kiro 上游流读取失败")
			}
			if err := conv.Feed(chunk.Payload, emit); err != nil {
				return api.ExecutorResponse{}, err
			}
			if chunk.Done {
				break
			}
		}
		return conv.Finish(emit)
	}
	if !stream {
		out, e := pump()
		out.Headers = http.Header{"Content-Type": {"application/json"}}
		return out, e
	}
	go func() {
		end := object{"stream_id": streamID}
		defer func() {
			if recover() != nil {
				end["error"] = "Kiro 流处理失败"
			}
			_ = c.call(abi.MethodHostStreamClose, end, nil)
		}()
		if _, err := pump(); err != nil {
			end["error"] = err.Error()
		}
	}()
	return object{"headers": http.Header{"Content-Type": {"text/event-stream"}, "Cache-Control": {"no-cache"}}}, nil
}
