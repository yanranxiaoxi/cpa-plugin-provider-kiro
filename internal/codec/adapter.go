package kiro

import (
	"encoding/json"
	"errors"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Conversation owns the decoder and response state of exactly one request.
type Conversation struct {
	conv      convertedRequest
	decoder   Decoder
	stream    *sseStream
	collector responseCollector
	started   bool
	total     int
}

type Emit func([]byte, []api.UsageMeasurement) error

func Prepare(req api.ExecutorRequest, profile string, stream bool) (*Conversation, []byte, error) {
	var fields map[string]json.RawMessage
	if len(req.Payload) > 32<<20 || json.Unmarshal(req.Payload, &fields) != nil || fields == nil || req.Model == "" {
		return nil, nil, errors.New("invalid Kiro request")
	}
	fields["model"], _ = json.Marshal(req.Model)
	raw, _ := json.Marshal(fields)
	conv, err := convertClaudeRequest(raw, Credential{ProfileArn: profile}, nil)
	if err != nil {
		return nil, nil, errors.New("Kiro 请求格式或消息内容无效")
	}
	conv.applyClientPreferences(req)
	body, e := json.Marshal(conv.Payload)
	if e != nil {
		return nil, nil, e
	}
	c := &Conversation{conv: conv}
	if stream {
		c.stream = newSSEStream(conv)
	}
	return c, body, nil
}
func (c *Conversation) send(events []sseEvent, final bool, emit Emit) error {
	if !c.started && len(events) > 0 {
		events = append(c.stream.start(), events...)
		c.started = true
	}
	chunks := sseChunks(events)
	for i, b := range chunks {
		var m []api.UsageMeasurement
		if final && i == len(chunks)-1 {
			m = c.stream.measurements()
		}
		if err := emit(b, m); err != nil {
			return err
		}
	}
	return nil
}
func (c *Conversation) Feed(buf []byte, emit Emit) error {
	c.total += len(buf)
	if c.total > 64<<20 {
		return errors.New("Kiro 响应超过大小限制")
	}
	frames := c.decoder.Feed(buf)
	if c.decoder.Skipped > 0 {
		return errors.New("Kiro 事件流校验失败")
	}
	for _, frame := range frames {
		ev, e := DecodeEvent(frame)
		if e != nil {
			return errors.New("Kiro 事件格式错误")
		}
		if c.stream == nil {
			c.collector.add(ev)
			if c.collector.streamErr != nil {
				return errors.New("Kiro 上游返回异常事件")
			}
			continue
		}
		events := c.stream.handle(ev)
		if c.stream.streamErr != nil {
			return errors.New("Kiro 上游流中断")
		}
		if e = c.send(events, false, emit); e != nil {
			return e
		}
	}
	return nil
}
func (c *Conversation) Finish(emit Emit) (api.ExecutorResponse, error) {
	var out api.ExecutorResponse
	if e := c.decoder.Finish(); e != nil {
		return out, e
	}
	if c.stream != nil {
		events := c.stream.finish()
		if c.stream.streamErr != nil {
			return out, errors.New("Kiro 流未完整结束")
		}
		return out, c.send(events, true, emit)
	}
	if c.collector.validate() != nil {
		return out, errors.New("Kiro 返回了不完整的回复")
	}
	out.Payload = c.collector.message(c.conv)
	out.UsageMeasurements = c.collector.measurements()
	return out, nil
}
