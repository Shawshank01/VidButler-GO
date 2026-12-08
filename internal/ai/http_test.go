package ai

import (
	"context"
	"errors"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderErrorRouting(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, kind string
	}{
		{401, "private-key", "auth"},
		{403, "private-key", "auth"},
		{400, `{"error":{"code":"API_KEY_INVALID","message":"private-key"}}`, "auth"},
		{404, "private-key", "not_found"},
		{429, "private-key", "rate_limit"},
	} {
		t.Run(tc.kind+" "+strconv.Itoa(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c, err := NewClient("ollama", settings.Config{BaseURL: srv.URL}, "")
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Chat(t.Context(), nil, nil, nil)
			var failure *ProviderHTTPError
			if !errors.As(err, &failure) || failure.Status != tc.status || failure.Kind() != tc.kind ||
				strings.Contains(failure.Error(), "private-key") {
				t.Fatal(err)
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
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
