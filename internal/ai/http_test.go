package ai

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderErrorRouting(t *testing.T) {
	for _, tc := range []struct {
		status             int
		body, kind, advice string
	}{
		{401, "private-key", "auth", "Check your API key"},
		{403, "private-key", "auth", "Check your API key"},
		{400, `{"error":{"code":"API_KEY_INVALID","message":"private-key"}}`, "auth", "Check your API key"},
		{400, "private-key", "bad_request", "Check the model and server address"},
		{413, "private-key: maximum context length exceeded", "context_length", "Shorten your request"},
		{404, "private-key", "not_found", "Check the model and server address"},
		{429, "private-key", "rate_limit", "Wait"},
		{503, "private-key", "server", "Try again in a minute"},
	} {
		t.Run(tc.kind+" "+strconv.Itoa(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 429 && r.URL.Path == "/api/tags" {
					w.Header().Set("Retry-After", "2.5")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c, err := NewClient("ollama", settings.Config{BaseURL: srv.URL}, "")
			if err != nil {
				t.Fatal(err)
			}
			c.retryBaseDelay = time.Millisecond
			_, chatErr := c.Chat(t.Context(), nil, nil, nil)
			_, checkErr := c.TestConnection(t.Context())
			for _, err := range []error{chatErr, checkErr} {
				var failure *ProviderHTTPError
				if !errors.As(err, &failure) || failure.Status != tc.status || FailureKind(err) != tc.kind ||
					strings.Contains(err.Error(), "private-key") || !strings.Contains(err.Error(), tc.advice) {
					t.Fatal(err)
				}
			}
			if tc.status == 429 && !strings.Contains(checkErr.Error(), "Wait 3 s") {
				t.Fatal(checkErr)
			}
		})
	}
}

func TestThinkingFallback(t *testing.T) {
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("x-goog-api-key") != "fixture" {
			t.Error("missing header")
		}
		if count == 1 {
			w.WriteHeader(400)
			w.Write([]byte("unsupported thinking_level"))
			return
		}
		if strings.Contains(string(body), "thinking_level") {
			t.Error("thinking_level sent on fallback")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"ok","steps":[{"type":"model_output","content":[{"type":"text","text":"hello"}]}]}`))
	}))
	defer srv.Close()
	c, _ := NewClient("gemini", settings.Config{}, "fixture")
	c.endpoint = srv.URL
	m, e := c.Chat(t.Context(), []Message{{Role: "user", Text: "hello"}}, nil, nil)
	if e != nil || m.Text != "hello" || count != 2 {
		t.Fatal(m, e, count)
	}
}

func TestThinkingFallbackHasItsOwnTransientRetry(t *testing.T) {
	for _, tc := range []struct {
		name        string
		statuses    []int
		retries     int
		finalStatus int
	}{
		{"server error after thinking rejection", []int{400, 503, 200}, 1, 0},
		{"rate limit after thinking rejection", []int{400, 429, 200}, 1, 0},
		{"transient error for each payload", []int{503, 400, 503, 200}, 2, 0},
		{"retry limit for fallback payload", []int{400, 503, 503}, 1, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				index := int(requests.Add(1)) - 1
				if index >= len(tc.statuses) {
					t.Error("unexpected request after retry budget")
					w.WriteHeader(400)
					return
				}
				body, _ := io.ReadAll(r.Body)
				thinking := !slices.Contains(tc.statuses[:index], 400)
				if strings.Contains(string(body), "thinking_level") != thinking {
					t.Errorf("request %d thinking setting: %s", index+1, body)
				}
				switch status := tc.statuses[index]; status {
				case 400:
					w.WriteHeader(status)
					io.WriteString(w, "unsupported thinking_level")
				case 200:
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"id":"ok","steps":[{"type":"model_output","content":[{"type":"text","text":"hello"}]}]}`)
				default:
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)
				}
			}))
			defer srv.Close()
			c, err := NewClient("gemini", settings.Config{}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			c.endpoint = srv.URL
			retries := 0
			ctx := WithEvents(t.Context(), func(event map[string]any) {
				if event["type"] == "retrying" {
					retries++
				}
			})
			reply, err := c.Chat(ctx, []Message{{Role: "user", Text: "hello"}}, nil, nil)
			if tc.finalStatus != 0 {
				var failure *ProviderHTTPError
				if !errors.As(err, &failure) || failure.Status != tc.finalStatus {
					t.Fatal(reply, err)
				}
			} else if err != nil || reply.Text != "hello" {
				t.Fatal(reply, err)
			}
			if got := int(requests.Load()); got != len(tc.statuses) || retries != tc.retries {
				t.Fatal(got, retries)
			}
		})
	}
}
func TestRedirectNeverForwardsKey(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed credentialed redirect") }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, _ := NewClient("cohere", settings.Config{}, "private-fixture")
	c.endpoint = srv.URL
	_, e := c.Chat(t.Context(), nil, nil, nil)
	if e == nil || strings.Contains(e.Error(), "private-fixture") {
		t.Fatal("unsafe error")
	}
}
func TestCancelledBackoff(t *testing.T) {
	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit <- struct{}{}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	c, _ := NewClient("ollama", settings.Config{}, "")
	c.endpoint = srv.URL
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := c.Chat(ctx, nil, nil, nil); done <- e }()
	<-hit
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("missing cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation stalled")
	}
}

func TestParseGoogleRetryDelay(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  time.Duration
		ok    bool
	}{
		{"5s", 5 * time.Second, true},
		{" 1.25s ", 1250 * time.Millisecond, true},
		{"250ms", 250 * time.Millisecond, true},
		{"0s", 0, true},
		{"-5s", 0, false},
		{"5m", 0, false},
		{"soon", 0, false},
	} {
		got, ok := parseGoogleRetryDelay(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseGoogleRetryDelay(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRetryAfterHeaderAndFallback(t *testing.T) {
	const bodyDelay = `{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2s"}]}}`
	const transient = `{"error":{"status":"RESOURCE_EXHAUSTED","message":"Try again later."}}`
	const quota = `{"error":{"message":"Exceeded your daily quota."}}`
	for _, tc := range []struct {
		name, header, body string
		status             int
		delay              time.Duration
		explicit, retry    bool
	}{
		{"fractional header takes precedence", " 1.5\t", bodyDelay, 429, 1500 * time.Millisecond, true, true},
		{"fraction rounds up", "0.0011", "", 429, 2 * time.Millisecond, true, true},
		{"HTTP date", time.Unix(0, 0).UTC().Format(http.TimeFormat), "", 429, 0, true, true},
		{"malformed header falls back to delay", "unknown", bodyDelay, 429, 2 * time.Second, true, true},
		{"missing header falls back to delay", "", bodyDelay, 429, 2 * time.Second, true, true},
		{"malformed header falls back to transient", "unknown", transient, 429, time.Millisecond, false, true},
		{"malformed header with daily quota", "unknown", quota, 429, 0, false, false},
		{"exponent is malformed", "1e0", bodyDelay, 429, 2 * time.Second, true, true},
		{"negative is malformed", "-1.0", bodyDelay, 429, 2 * time.Second, true, true},
		{"valid header exceeds auto-retry limit", "60.01", bodyDelay, 429, 60010 * time.Millisecond, true, false},
		{"server error body fallback", "unknown", bodyDelay, 503, 2 * time.Second, true, true},
		{"server error default fallback", "unknown", "", 503, time.Millisecond, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delay, explicitDelay, explicit, retry, _ := resolveRetryPlan(tc.status, tc.header, []byte(tc.body), 0, time.Millisecond)
			if delay != tc.delay || explicit != tc.explicit || retry != tc.retry ||
				(explicit && explicitDelay != delay) || (!explicit && explicitDelay != 0) {
				t.Fatalf("plan = %v, %v, %v, %v", delay, explicitDelay, explicit, retry)
			}
		})
	}
}

func TestConnectionReportsModelVerification(t *testing.T) {
	for _, tc := range []struct {
		name, provider, path, body, message string
		status                              int
	}{
		{"verified OpenAI model", "openai-compatible", "/models", `{"data":[{"id":"fixture"}]}`, `Model "fixture" is available.`, 200},
		{"no model list", "openai-compatible", "/models", "", `Server reachable. Model "fixture" could not be verified.`, 404},
		{"empty model list", "openai-compatible", "/models", `{"data":[]}`, `Server reachable. Model "fixture" could not be verified.`, 200},
		{"installed Ollama model", "ollama", "/api/tags", `{"models":[{"name":"fixture:latest"}]}`, `Connected to Ollama. Model "fixture" is available.`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c, err := NewClient(tc.provider, settings.Config{BaseURL: srv.URL, Model: "fixture"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if message, err := c.TestConnection(t.Context()); err != nil || message != tc.message {
				t.Fatalf("connection check = %q, %v", message, err)
			}
		})
	}
}

func TestGoogleModelPrefixes(t *testing.T) {
	const model = "gemini-2.5-flash"
	const vertexPath = "/v1/publishers/google/models/" + model
	for _, tc := range []struct {
		provider, prefix, chatPath, checkPath, checkMethod, reply string
	}{
		{"gemini", "models/", "/v1beta/interactions", "/v1beta/models/" + model, http.MethodGet,
			`{"id":"fixture","output_text":"Ready"}`},
		{"vertex-ai", "models/", vertexPath + ":streamGenerateContent?alt=sse", vertexPath + ":countTokens", http.MethodPost,
			`{"candidates":[{"content":{"parts":[{"text":"Ready"}]},"finishReason":"STOP"}]}`},
		{"vertex-ai", "publishers/google/models/", vertexPath + ":streamGenerateContent?alt=sse", vertexPath + ":countTokens", http.MethodPost,
			`{"candidates":[{"content":{"parts":[{"text":"Ready"}]},"finishReason":"STOP"}]}`},
	} {
		t.Run(tc.provider+"/"+tc.prefix, func(t *testing.T) {
			client, err := NewClient(tc.provider, settings.Config{Model: tc.prefix + model}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			target, err := url.Parse(client.endpoint)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.RequestURI == tc.chatPath:
					if tc.provider == "gemini" {
						var payload object
						if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["model"] != model {
							t.Errorf("Gemini chat model = %v, %v", payload["model"], err)
						}
					}
					io.WriteString(w, tc.reply)
				case r.Method == tc.checkMethod && r.RequestURI == tc.checkPath:
					io.WriteString(w, `{"totalTokens":1}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.RequestURI)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			client.endpoint = server.URL + target.RequestURI()
			if reply, err := client.Chat(t.Context(), []Message{{Role: "user", Text: "Hi"}}, nil, nil); err != nil || reply.Text != "Ready" {
				t.Fatal(reply, err)
			}
			if message, err := client.TestConnection(t.Context()); err != nil || !strings.HasSuffix(message, "using "+model+".") {
				t.Fatal(message, err)
			}
		})
	}
}

func TestVertexAIRetryInfoFromBody(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "unknown")
			w.WriteHeader(429)
			io.WriteString(w, `[{"error":{"code":429,"message":"Resource exhausted. Please try again later.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"0.02s"},{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"RequestsPerMinutePerProject"}]}]}}]`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"Recovered"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()

	c, err := NewClient("vertex-ai", settings.Config{}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	c.endpoint = srv.URL
	c.retryBaseDelay = 60 * time.Second
	var retries []int64
	ctx := WithEvents(t.Context(), func(event map[string]any) {
		if event["type"] == "retrying" {
			if ms, ok := event["delayMs"].(int64); ok {
				retries = append(retries, ms)
			}
		}
	})
	started := time.Now()
	reply, err := c.Chat(ctx, []Message{{Role: "user", Text: "hello"}}, nil, nil)
	if err != nil || reply.Text != "Recovered" || attempts.Load() != 2 || len(retries) != 1 || retries[0] != 20 {
		t.Fatal(reply, err, attempts.Load(), retries)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatal("RetryInfo delay did not override retryBaseDelay")
	}

	// RetryInfo > 60s fails immediately and surfaces the wait hint.
	longSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"Resource exhausted.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"90s"}]}}`)
	}))
	defer longSrv.Close()
	c.endpoint = longSrv.URL
	c.retryBaseDelay = time.Millisecond
	_, err = c.Chat(t.Context(), []Message{{Role: "user", Text: "hello"}}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Wait 90 s") {
		t.Fatal(err)
	}
}

func TestTransientVertexAIRateLimitAndDailyQuota(t *testing.T) {
	transientBody := `{"error":{"code":429,"message":"Resource exhausted. Please try again later.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"GenerateContentRequestsPerMinutePerProject"}]}]}}`
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(429)
			io.WriteString(w, transientBody)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"Done"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()

	c, err := NewClient("vertex-ai", settings.Config{}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	c.endpoint = srv.URL
	c.retryBaseDelay = time.Millisecond
	reply, err := c.Chat(t.Context(), []Message{{Role: "user", Text: "hi"}}, nil, nil)
	if err != nil || reply.Text != "Done" || calls.Load() != 3 {
		t.Fatal(reply, err, calls.Load())
	}

	// Exhausting all retries includes the QuotaFailure ID in the returned error.
	var failCalls atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failCalls.Add(1)
		w.WriteHeader(429)
		io.WriteString(w, transientBody)
	}))
	defer failSrv.Close()
	c.endpoint = failSrv.URL
	_, err = c.Chat(t.Context(), []Message{{Role: "user", Text: "hi"}}, nil, nil)
	if err == nil || failCalls.Load() != 3 || !strings.Contains(err.Error(), "GenerateContentRequestsPerMinutePerProject") {
		t.Fatal(err, failCalls.Load())
	}

	// PerDay hard quota fails immediately without retrying.
	var dailyCalls atomic.Int32
	dailySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dailyCalls.Add(1)
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"code":429,"message":"Resource exhausted. Please try again later.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"GenerateContentRequestsPerDayPerProject"}]}]}}`)
	}))
	defer dailySrv.Close()
	c.endpoint = dailySrv.URL
	_, err = c.Chat(t.Context(), []Message{{Role: "user", Text: "hi"}}, nil, nil)
	if err == nil || dailyCalls.Load() != 1 {
		t.Fatal(err, dailyCalls.Load())
	}
}

func TestGeminiStreamFallsBackBeforeEmittingText(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(strconv.FormatBool(partial), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload fields
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if requests.Add(1) == 1 {
					if payload["stream"] != true {
						t.Error("initial request must stream")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					if partial {
						io.WriteString(w, "data: {\"type\":\"step.delta\",\"delta\":{\"text\":\"Partial\"}}\n\n")
					}
					io.WriteString(w, "data: {\"type\":\"error\",\"error\":{\"code\":\"gateway_timeout\"}}\n\n")
					return
				}
				if payload["stream"] != nil || payload["previous_interaction_id"] != "previous" {
					t.Errorf("unexpected fallback payload: %v", payload)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"next","steps":[{"type":"function_call","id":"a","name":"list_downloads","arguments":"{"}]}`)
			}))
			defer server.Close()
			client, err := NewClient("gemini", settings.Config{}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			client.endpoint = server.URL
			var emitted string
			reply, err := client.Chat(t.Context(), []Message{{Role: "assistant", Interaction: "previous"}}, nil, func(delta string) {
				emitted += delta
			})
			if partial {
				if !errors.Is(err, streamInterrupted) || requests.Load() != 1 || emitted != "Partial" {
					t.Fatal(reply, err, requests.Load(), emitted)
				}
			} else if err != nil || requests.Load() != 2 || len(reply.Calls) != 1 || string(reply.Calls[0].Args) != "{}" {
				t.Fatal(reply, err, requests.Load())
			}
		})
	}
}

func TestProviderRedirectsStayOnConfiguredOrigin(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached a different origin")
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat":
			http.Redirect(w, r, "/chat", http.StatusTemporaryRedirect)
		case "/chat":
			var payload fields
			if err := json.NewDecoder(r.Body).Decode(&payload); r.Method != "POST" || err != nil ||
				obj(payload["options"])["temperature"] != 0.2 {
				t.Error("redirect dropped the Ollama chat payload", err)
			}
			io.WriteString(w, "{\"message\":{\"content\":\"hello\"},\"done\":true}\n")
		case "/leave":
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()
	client, err := NewClient("ollama", settings.Config{BaseURL: srv.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := client.Chat(t.Context(), nil, nil, nil)
	if err != nil || msg.Text != "hello" {
		t.Fatal(msg, err)
	}
	client.endpoint = srv.URL + "/leave"
	var providerErr *ProviderHTTPError
	_, err = client.Chat(t.Context(), nil, nil, nil)
	if !errors.As(err, &providerErr) || providerErr.Status != http.StatusTemporaryRedirect {
		t.Fatal(err)
	}
}

func TestEditableProviderURLWithCredentialsAndQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "demo" || password != "test-password" || r.URL.Query().Get("tenant") != "example" {
			t.Error("provider credentials or query were lost")
		}
		switch r.URL.Path {
		case "/prefix/api/chat":
			io.WriteString(w, "{\"message\":{\"content\":\"Ready.\"},\"done\":true}\n")
		case "/prefix/api/tags":
			io.WriteString(w, `{"models":[{"name":"demo"}]}`)
		case "/prefix/api/ps":
			io.WriteString(w, `{"models":[{"name":"demo","context_length":4096}]}`)
		default:
			t.Error("unexpected provider path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	base := strings.Replace(server.URL, "http://", "http://demo:test-password@", 1) + "/prefix/?tenant=example#ui"
	config := settings.Config{BaseURL: base, Model: "demo"}
	client, err := NewClient("ollama", config, "")
	if err != nil {
		t.Fatal(err)
	}
	if msg, err := client.Chat(t.Context(), nil, nil, nil); err != nil || msg.Text != "Ready." {
		t.Fatal(msg, err)
	}
	if message, err := client.TestConnection(t.Context()); err != nil || !strings.Contains(message, "available") {
		t.Fatal(message, err)
	}
	if budget := client.transcriptBudget(t.Context(), ""); budget != 4096 {
		t.Fatal(budget)
	}
	if want := server.URL + "/prefix"; ServerAddress("ollama", config) != want || strings.Contains(ServerIdentity("ollama", config), "test-password") {
		t.Fatal("server identity exposed credentials or lost the base path")
	}
	if client, err := NewClient("gemini", settings.Config{BaseURL: base}, "fixture"); err != nil ||
		!strings.HasPrefix(client.endpoint, endpoints["gemini"].base+"/") {
		t.Fatal("Gemini did not use its fixed endpoint", err)
	}
}
