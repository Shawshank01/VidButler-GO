package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

type endpoint struct{ base, path, model string }

var endpoints = map[string]endpoint{
	"cohere":            {"https://api.cohere.com", "/v2/chat", "command-a-plus-05-2026"},
	"xai":               {"https://api.x.ai/v1", "/responses", "grok-4.3"},
	"gemini":            {"https://generativelanguage.googleapis.com/v1beta", "/interactions", "gemini-3.5-flash-lite"},
	"vertex-ai":         {"https://aiplatform.googleapis.com/v1", "", "gemini-3.8-flash"},
	"ollama":            {"http://127.0.0.1:11434", "/api/chat", "lfm3:1.7b"},
	"openai-compatible": {"https://api.openai.com/v1", "/chat/completions", ""},
}

type Client struct {
	id, model, endpoint, key string
	config                   settings.Config
	http                     *http.Client
	retryBaseDelay           time.Duration
	mediaContext             media.Context
}

func NewClient(id string, c settings.Config, key string) (*Client, error) {
	s := settings.Preferences{Provider: id, Configs: map[string]settings.Config{id: c}, Mode: "ai", Confirm: "risky", ProxyType: "socks5", Language: "auto"}
	if e := s.Validate(); e != nil {
		return nil, &SettingsError{Message: e.Error()}
	}
	ep := endpoints[id]
	if c.Model != "" {
		ep.model = c.Model
	}
	const vertexModelPrefix = "publishers/google/models/"
	switch {
	case id == "vertex-ai" && strings.HasPrefix(ep.model, vertexModelPrefix):
		ep.model = strings.TrimPrefix(ep.model, vertexModelPrefix)
	case id == "gemini" || id == "vertex-ai":
		ep.model = strings.TrimPrefix(ep.model, "models/")
	}
	if ep.model == "" {
		return nil, &SettingsError{Message: "Set a model in AI Settings."}
	}
	ep.base = providerBase(id, c)
	if id != "openai-compatible" && id != "ollama" && key == "" {
		return nil, &SettingsError{Message: "Set the provider’s API key in AI Settings."}
	}
	if id == "vertex-ai" {
		ep.path = "/" + vertexModelPrefix + url.PathEscape(ep.model) + ":streamGenerateContent?alt=sse"
	}
	timeout := 4 * time.Minute
	if id == "ollama" {
		timeout = 5 * time.Minute
	}
	return &Client{id: id, model: ep.model, endpoint: endpointPath(ep.base, "", ep.path), key: key, config: c, http: &http.Client{Timeout: timeout, CheckRedirect: providerRedirect}}, nil
}

// WithMediaContext binds the prompt to the same settings snapshot as the tools.
func (c Client) WithMediaContext(mediaContext media.Context) *Client {
	c.mediaContext = mediaContext
	return &c
}

func providerRedirect(req *http.Request, via []*http.Request) error {
	origin := via[0].URL
	if len(via) >= 10 || (req.URL.User != nil && (origin.User == nil || req.URL.User.String() != origin.User.String())) || !strings.EqualFold(origin.Host, req.URL.Host) || origin.Scheme != req.URL.Scheme {
		return http.ErrUseLastResponse
	}
	return nil
}

var retryAfterSeconds = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)

func parseRetryAfterHeader(header string) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if retryAfterSeconds.MatchString(header) {
		n, err := strconv.ParseFloat(header, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		return time.Duration(math.Ceil(min(n, 86400)*1000)) * time.Millisecond, true
	}
	if date, e := http.ParseTime(header); e == nil {
		return max(0, time.Until(date)), true
	}
	return 0, false
}

func resolveRetryPlan(status int, header string, body []byte, attempt int, retryBase time.Duration) (delay time.Duration, explicitRetryAfter time.Duration, hasExplicit bool, retryable bool, quotaHint string) {
	if retryBase <= 0 {
		retryBase = 3 * time.Second
	}
	var bodyInfo rateLimitBodyInfo
	if len(body) > 0 && (status == http.StatusTooManyRequests || status >= http.StatusInternalServerError) {
		bodyInfo = parseRateLimitBody(body)
		quotaHint = bodyInfo.quotaHint
	}
	switch status {
	case 0, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusTooManyRequests:
	default:
		return 0, 0, false, false, quotaHint
	}
	if d, ok := parseRetryAfterHeader(header); ok {
		return d, d, true, d <= time.Minute, quotaHint
	}
	if bodyInfo.hasRetryAfter {
		d := bodyInfo.retryAfter
		return d, d, true, d <= time.Minute, quotaHint
	}
	base := retryBase << attempt
	if status != http.StatusTooManyRequests {
		return base, 0, false, true, quotaHint
	}
	if !bodyInfo.transient {
		return 0, 0, false, false, quotaHint
	}
	if base >= 100*time.Millisecond {
		base += time.Duration(rand.Int64N(int64(min(time.Second, base/4)) + 1))
	}
	return base, 0, false, true, quotaHint
}

func (c *Client) Chat(ctx context.Context, h []Message, tools []Declaration, onText func(string)) (Message, error) {
	return c.chat(ctx, systemPrompt(c.mediaContext), h, tools, onText)
}

func (c *Client) chat(ctx context.Context, system string, h []Message, tools []Declaration, onText func(string)) (Message, error) {
	const defaultMaxRetries = 1
	const rateLimitMaxRetries = 2
	payload := c.payload(system, h, tools)
	body, e := json.Marshal(payload)
	if e != nil {
		return Message{}, e
	}
	attempts := 0
	geminiFallback := false
	for {
		req, e := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(body))
		if e != nil {
			return Message{}, errors.New("invalid request")
		}
		req.Header.Set("Content-Type", "application/json")
		if geminiFallback {
			req.Header.Set("Accept", "application/json")
		} else {
			req.Header.Set("Accept", "text/event-stream, application/x-ndjson")
		}
		c.authorize(req)
		res, e := c.http.Do(req)
		status := 0
		after := ""
		invalidKey := false
		contextLimit := false
		var bodySnippet []byte
		if e == nil {
			status = res.StatusCode
			if status >= 200 && status < 300 {
				if geminiFallback || strings.Contains(res.Header.Get("Content-Type"), "application/json") && c.id != "ollama" {
					reply, err := c.document(res.Body, onText)
					res.Body.Close()
					return reply, err
				}
				emitted := false
				reply, err := c.stream(res.Body, func(text string) {
					emitted = true
					if onText != nil {
						onText(text)
					}
				})
				res.Body.Close()
				if c.id == "gemini" && !emitted && ctx.Err() == nil && errors.Is(err, streamInterrupted) {
					geminiFallback = true
					delete(payload, "stream")
					body, e = json.Marshal(payload)
					if e != nil {
						return Message{}, e
					}
					event(ctx, fields{"type": "retrying", "provider": c.id, "delayMs": 0, "attempt": 1, "retries": 1, "reason": "response stream interrupted"})
					continue
				}
				if ctx.Err() != nil {
					return Message{}, ctx.Err()
				}
				return reply, err
			}
			if status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
				bodySnippet, _ = io.ReadAll(io.LimitReader(res.Body, 8192))
				detail := bytes.ToLower(bodySnippet)
				contextLimit = contextLimitMessage.Match(bodySnippet)
				invalidKey = status == http.StatusBadRequest && (bytes.Contains(detail, []byte("api_key_invalid")) || bytes.Contains(detail, []byte("api key not valid")))
				if status == http.StatusBadRequest && !contextLimit && !invalidKey && (payload["generation_config"] != nil || payload["generationConfig"] != nil) && bytes.Contains(detail, []byte("thinking")) {
					res.Body.Close()
					delete(payload, "generation_config")
					delete(payload, "generationConfig")
					body, e = json.Marshal(payload)
					if e != nil {
						return Message{}, e
					}
					// The request without thinking settings has its own transient retry.
					attempts = 0
					continue
				}
			}
			after = res.Header.Get("Retry-After")
			res.Body.Close()
		}
		if ctx.Err() != nil {
			return Message{}, ctx.Err()
		}
		if errors.Is(e, context.DeadlineExceeded) {
			return Message{}, context.DeadlineExceeded
		}
		maxRetries := defaultMaxRetries
		if status == http.StatusTooManyRequests {
			maxRetries = rateLimitMaxRetries
		}
		delay, explicitRetryAfter, _, ok, quotaHint := resolveRetryPlan(status, after, bodySnippet, attempts, c.retryBaseDelay)
		if geminiFallback || attempts >= maxRetries || !ok {
			if status == 0 {
				return Message{}, errors.New("provider connection failed")
			}
			return Message{}, &ProviderHTTPError{
				Status:       status,
				invalidKey:   invalidKey,
				contextLimit: contextLimit,
				retryAfter:   explicitRetryAfter,
				quotaHint:    quotaHint,
			}
		}
		attempts++
		reason := "temporary provider failure"
		if status > 0 {
			reason = fmt.Sprintf("HTTP %d", status)
		}
		event(ctx, map[string]any{"type": "retrying", "provider": c.id, "delayMs": delay.Milliseconds(), "attempt": attempts, "retries": maxRetries, "reason": reason})
		select {
		case <-ctx.Done():
			return Message{}, ctx.Err()
		case <-time.After(delay):
		}
	}
}
func (c *Client) stream(r io.Reader, onText func(string)) (Message, error) {
	const limit = 8 << 20
	reader := &io.LimitedReader{R: r, N: limit + 1}
	sc := bufio.NewScanner(reader)
	sc.Buffer(make([]byte, 4096), limit)
	s := newStream(c.id, onText)
	var lines []string
	doneMarker := false
	dispatch := func() error {
		if len(lines) == 0 {
			return nil
		}
		data := strings.Join(lines, "\n")
		lines = nil
		if strings.TrimSpace(data) == "[DONE]" {
			if c.id == "openai-compatible" {
				s.done = true
				doneMarker = true
			}
			return nil
		}
		return s.event([]byte(data))
	}
	for sc.Scan() {
		line := sc.Text()
		if c.id == "ollama" {
			if strings.TrimSpace(line) != "" {
				if e := s.event(sc.Bytes()); e != nil {
					return Message{}, e
				}
			}
		} else if line == "" {
			if e := dispatch(); e != nil {
				return Message{}, e
			}
			if doneMarker {
				break
			}
		} else if strings.HasPrefix(line, "data:") {
			lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if e := sc.Err(); e != nil {
		return Message{}, streamInterrupted
	}
	if reader.N == 0 {
		return Message{}, errors.New("provider response too large")
	}
	if e := dispatch(); e != nil {
		return Message{}, e
	}
	if c.id == "gemini" && !s.done {
		return Message{}, streamInterrupted
	}
	return s.finish()
}
