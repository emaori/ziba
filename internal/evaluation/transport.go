package evaluation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// meter is used sequentially by Run. Every actual SDK attempt, including
// retries, passes through it. Offline and replay have no forwarding path.
type meter struct {
	opts                                      Options
	provider                                  string
	script                                    []Reply
	recorded                                  []Exchange
	exchanges                                 []Exchange
	requests, input, output, unknown, charged int
	blocked                                   string
}

func (m *meter) RoundTrip(req *http.Request) (*http.Response, error) {
	started := time.Now()
	body, err := io.ReadAll(io.LimitReader(req.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var params map[string]any
	if err = json.Unmarshal(body, &params); err != nil {
		return nil, err
	}
	stage := "summary"
	if params["response_format"] != nil || params["output_config"] != nil {
		stage = "assessment"
	}
	if (m.opts.Mode == "live" || m.opts.Mode == "replay") && m.opts.MaxOutputTokens > 0 {
		// Keep the production prompts, schema and tuning. Explicit evaluation
		// output limits are recorded in the request fingerprint and report.
		if m.provider == "openai" {
			params["max_completion_tokens"] = m.opts.MaxOutputTokens
		} else {
			params["max_tokens"] = m.opts.MaxOutputTokens
		}
		body, _ = json.Marshal(params)
	}
	inputReservation := len(body) + 4096
	available := m.opts.MaxTokens - m.charged
	if m.opts.Mode == "live" && (m.requests >= m.opts.MaxRequests || inputReservation > available || m.opts.MaxOutputTokens > available-inputReservation) {
		m.blocked = "request/token budget cannot reserve the next call"
		return response(req, 400, []byte(`{"error":{"message":"evaluation budget exhausted","type":"invalid_request_error"}}`)), nil
	}
	reservation := inputReservation + m.opts.MaxOutputTokens
	var raw []byte
	status := 200
	var transportErr error
	switch m.opts.Mode {
	case "offline":
		if len(m.script) == 0 || m.script[0].Stage != stage {
			transportErr = fmt.Errorf("unexpected %s request in offline script", stage)
			break
		}
		reply := m.script[0]
		m.script = m.script[1:]
		status, raw = envelope(m.provider, reply)
	case "replay":
		if len(m.recorded) == 0 || m.recorded[0].Stage != stage {
			transportErr = fmt.Errorf("no recorded %s exchange", stage)
			break
		}
		e := m.recorded[0]
		m.recorded = m.recorded[1:]
		status, raw = e.Status, e.Response
		if e.ResponseText != "" {
			raw = []byte(e.ResponseText)
		}
		if e.Error != "" {
			transportErr = fmt.Errorf("recorded transport failure: %s", e.Error)
		}
	case "live":
		// Only the selected
		// provider's HTTPS endpoint may receive the explicit API key.
		allowed := "api.openai.com"
		if m.provider == "claude" {
			allowed = "api.anthropic.com"
		}
		if req.URL.Scheme != "https" || req.URL.Host != allowed {
			return nil, fmt.Errorf("unexpected provider endpoint")
		}
		clone := req.Clone(req.Context())
		clone.Body = io.NopCloser(bytes.NewReader(body))
		clone.ContentLength = int64(len(body))
		transport := m.opts.Transport
		if transport == nil {
			transport = http.DefaultTransport
		}
		res, e := transport.RoundTrip(clone)
		transportErr = e
		if res != nil {
			status = res.StatusCode
			raw, err = io.ReadAll(io.LimitReader(res.Body, 8<<20))
			res.Body.Close()
			if err != nil {
				transportErr = err
			}
		}
	default:
		return nil, fmt.Errorf("invalid evaluation mode")
	}
	m.requests++
	e := Exchange{Stage: stage, Request: json.RawMessage(body), RequestHash: hash(params), Status: status, DurationMS: time.Since(started).Milliseconds()}
	if json.Valid(raw) {
		e.Response = []byte(redact(string(raw), m.opts.APIKey))
	} else if len(raw) > 0 {
		e.ResponseText = redact(string(raw), m.opts.APIKey)
	}
	if transportErr != nil {
		e.Error = redact(transportErr.Error(), m.opts.APIKey)
	}
	e.InputTokens, e.OutputTokens, e.UsageReported = readUsage(m.provider, raw)
	m.input += e.InputTokens
	m.output += e.OutputTokens
	if e.UsageReported {
		m.charged += e.InputTokens + e.OutputTokens
	} else {
		m.unknown++
		m.charged += reservation
	}
	m.exchanges = append(m.exchanges, e)
	if transportErr != nil {
		return nil, transportErr
	}
	return response(req, status, raw), nil
}

func redact(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[REDACTED]")
}

func response(req *http.Request, status int, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}
}

func envelope(provider string, r Reply) (int, []byte) {
	status := r.Status
	if status == 0 {
		status = 200
	}
	if status >= 400 {
		return status, r.Result
	}
	content := string(r.Result)
	if len(r.Result) > 0 && r.Result[0] == '"' {
		_ = json.Unmarshal(r.Result, &content)
	}
	stop := r.Stop
	var result any
	if provider == "openai" {
		if stop == "" {
			stop = "stop"
		}
		if stop == "incomplete" {
			stop = "length"
		}
		if stop == "refusal" {
			stop = "content_filter"
		}
		result = map[string]any{"id": "evaluation", "object": "chat.completion", "model": "fixture", "choices": []any{map[string]any{"index": 0, "finish_reason": stop, "message": map[string]any{"role": "assistant", "content": content}}}, "usage": map[string]any{
			"prompt_tokens": r.InputTokens, "completion_tokens": r.OutputTokens, "total_tokens": r.InputTokens + r.OutputTokens,
			"prompt_tokens_details":     map[string]int{"cached_tokens": 0},
			"completion_tokens_details": map[string]int{"reasoning_tokens": 0},
		}}
	} else {
		if stop == "" {
			stop = "end_turn"
		}
		if stop == "incomplete" {
			stop = "max_tokens"
		}
		result = map[string]any{"id": "evaluation", "type": "message", "model": "fixture", "role": "assistant", "content": []any{map[string]any{"type": "text", "text": content}}, "stop_reason": stop, "usage": map[string]any{
			"input_tokens": r.InputTokens, "output_tokens": r.OutputTokens,
			"cache_creation_input_tokens": 0, "cache_read_input_tokens": 0,
			"cache_creation": map[string]int{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": 0},
		}}
	}
	body, _ := json.Marshal(result)
	return status, body
}

func readUsage(provider string, body []byte) (int, int, bool) {
	var reply struct {
		Usage map[string]json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.Usage == nil {
		return 0, 0, false
	}
	in, out := "prompt_tokens", "completion_tokens"
	if provider == "claude" {
		in, out = "input_tokens", "output_tokens"
	}
	i, iok := usageCount(reply.Usage[in])
	o, ook := usageCount(reply.Usage[out])
	if !iok || !ook {
		return 0, 0, false
	}
	// Other usage fields may contain nested objects. Only decode the aggregate
	// counts; OpenAI's cached/reasoning details are already included in them.
	if provider == "claude" {
		for _, key := range []string{"cache_read_input_tokens", "cache_creation_input_tokens"} {
			if raw, present := reply.Usage[key]; present {
				count, ok := usageCount(raw)
				if !ok || i+count < i {
					return 0, 0, false
				}
				i += count
			}
		}
	}
	return i, o, true
}

func usageCount(raw json.RawMessage) (int, bool) {
	var count *int
	if json.Unmarshal(raw, &count) != nil || count == nil || *count < 0 {
		return 0, false
	}
	return *count, true
}

func userText(provider string, body []byte) string {
	var p struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &p)
	for _, message := range p.Messages {
		if message.Role != "user" {
			continue
		}
		var text string
		if json.Unmarshal(message.Content, &text) == nil {
			return text
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(message.Content, &blocks)
		var joined strings.Builder
		for _, b := range blocks {
			joined.WriteString(b.Text)
		}
		return joined.String()
	}
	return ""
}
