package desktop

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zalando/go-keyring"
)

type chatTestWindow struct {
	queryTestWindow
	onEvent func(*application.CustomEvent)
}

func (w chatTestWindow) DispatchWailsEvent(event *application.CustomEvent) {
	if w.onEvent != nil {
		w.onEvent(event)
	}
}

func TestExpiredApprovalIsClearedAndCannotBeConfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &Desktop{}
		ctx := context.WithValue(t.Context(), application.WindowKey, chatTestWindow{queryTestWindow: queryTestWindow{id: 1}})
		taskCtx, task, finish, err := d.begin(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		defer finish()
		wait, cancel := context.WithTimeout(taskCtx, time.Minute)
		defer cancel()
		d.requestApproval(wait, task, ai.Approval{Name: "download_video"})
		d.mu.Lock()
		expiredID := task.approval.id
		d.mu.Unlock()
		<-wait.Done()
		synctest.Wait()
		d.mu.Lock()
		retained := task.approval != nil
		d.mu.Unlock()
		if retained || d.Confirm(ctx, expiredID, true) {
			t.Fatal("expired approval was retained or accepted")
		}

		answer := d.requestApproval(taskCtx, task, ai.Approval{Name: "download_audio"})
		d.mu.Lock()
		currentID := task.approval.id
		d.mu.Unlock()
		if d.Confirm(ctx, expiredID, true) || !d.Confirm(ctx, currentID, true) || d.Confirm(ctx, currentID, true) {
			t.Fatal("expected only the current approval to be accepted once")
		}
		if !<-answer {
			t.Fatal("current approval did not deliver the answer")
		}
	})
}

func TestChatReturnsBusyFailure(t *testing.T) {
	d := &Desktop{}
	ctx := context.WithValue(t.Context(), application.WindowKey, queryTestWindow{id: 1})
	_, _, finish, err := d.begin(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	result, err := d.Chat(ctx, "Hello")
	failure := result.Error
	if err != nil || result.OK || failure == nil || failure.Kind != "busy" || failure.Message == "" {
		t.Fatal(result, err)
	}
}

func TestChatReportsStopReasonAndSteps(t *testing.T) {
	for _, tc := range []struct {
		reason, reply, wantText string
		steps                   int
	}{
		{"done", `{"message":{"content":"Ready."},"done":true}`, "Ready.", 1},
		{"max_steps", `{"message":{"tool_calls":[{"function":{"name":"list_downloads","arguments":{}}}]},"done":true}`, "stopped after 8 steps", 8},
		{"aborted", "", "Stopped.", 1},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			w := chatTestWindow{queryTestWindow: queryTestWindow{id: 1}, onEvent: func(event *application.CustomEvent) {
				data, _ := event.Data.(view)
				if tc.reason == "max_steps" && data["type"] == "assistant_text" {
					cancel()
				}
			}}
			ctx = context.WithValue(ctx, application.WindowKey, w)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.reason == "aborted" {
					cancel()
					return
				}
				io.WriteString(w, tc.reply)
			}))
			defer server.Close()
			d := &Desktop{core: backend.New(t.TempDir(), "")}
			if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
				p.Provider = "ollama"
				p.Configs["ollama"] = settings.Config{BaseURL: server.URL}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			result, err := d.Chat(ctx, "Hello")
			text := result.Text
			if err != nil || !result.OK || result.StoppedBecause != tc.reason || result.Steps != tc.steps || !strings.Contains(text, tc.wantText) {
				t.Fatal(result, err)
			}
		})
	}
}

func TestChatRedactsStoredAndInFlightKeys(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	d := &Desktop{core: backend.New(t.TempDir(), "")}
	const activeKey, otherKey = "fixture-primary-key", "fixture-secondary-key"
	const provider = "openai-compatible"
	if _, err := d.SaveKey(provider, activeKey); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveKey("cohere", otherKey); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+activeKey {
			t.Error("provider did not receive the active credential")
		}
		if _, err := d.SaveKey(provider, "fixture-replacement-key"); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprintf(w, `{"error":{"message":"quota reached","details":[{"violations":[{"quotaId":%q},{"quotaId":%q}]}]}}`, activeKey, otherKey)
	}))
	defer server.Close()
	if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
		p.Provider = provider
		p.Configs[provider] = settings.Config{BaseURL: server.URL, Model: "fixture"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), application.WindowKey, chatTestWindow{queryTestWindow: queryTestWindow{id: 1}})
	result, err := d.Chat(ctx, "Hello")
	failure := result.Error
	if failure == nil {
		t.Fatalf("missing chat failure: %v", err)
	}
	message := failure.Message
	if err != nil || result.OK || failure.Kind != "rate_limit" || !strings.Contains(message, "[***, ***]") ||
		strings.Contains(message, activeKey) || strings.Contains(message, otherKey) {
		t.Fatal("expected a redacted rate limit failure", failure.Kind, err)
	}
}

func TestConnectionErrorPreservesWordsMatchingShortKey(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	d := &Desktop{core: backend.New(t.TempDir(), "")}
	baseURL, model := server.URL, "fixture"
	_, err := d.TestConnection(t.Context(), Connection{
		ProviderUpdate: ProviderUpdate{Type: "openai-compatible", BaseURL: &baseURL, Model: &model}, APIKey: "he",
	})
	if err == nil || !strings.HasPrefix(err.Error(), "The provider denied access") {
		t.Fatal(err)
	}
}

func TestConnectionRedactsStoredAndTypedKeys(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	d := &Desktop{core: backend.New(t.TempDir(), "")}
	const storedKey, typedKey = "fixture-stored-key", "fixture-typed-key"
	if _, err := d.SaveKey("cohere", storedKey); err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+typedKey {
					t.Error("connection test did not use the typed API key")
				}
				w.WriteHeader(status)
				if status == http.StatusOK {
					fmt.Fprintf(w, `{"data":[{"id":%q}]}`, storedKey)
				} else {
					fmt.Fprintf(w, `{"error":{"message":"quota reached","details":[{"violations":[{"quotaId":%q},{"quotaId":%q}]}]}}`, storedKey, typedKey)
				}
			}))
			defer server.Close()
			baseURL, model := server.URL, storedKey
			message, err := d.TestConnection(t.Context(), Connection{
				ProviderUpdate: ProviderUpdate{Type: "openai-compatible", BaseURL: &baseURL, Model: &model}, APIKey: typedKey,
			})
			if status == http.StatusOK {
				if err != nil || message != `Model "***" is available.` {
					t.Fatal("expected the stored key to be redacted from the success message")
				}
			} else if err == nil || !strings.Contains(err.Error(), "[***, ***]") || strings.Contains(err.Error(), storedKey) || strings.Contains(err.Error(), typedKey) {
				t.Fatal("expected both keys to be redacted from the error")
			}
		})
	}
}

func TestProgressStopsWhenOwnerCloses(t *testing.T) {
	d := &Desktop{}
	var events int
	owner := chatTestWindow{queryTestWindow: queryTestWindow{id: 1}, onEvent: func(*application.CustomEvent) { events++ }}
	ctx := context.WithValue(t.Context(), application.WindowKey, owner)
	_, _, finish, err := d.begin(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if d.cancelWindow(queryTestWindow{id: 2}) {
		t.Fatal("unrelated window canceled task")
	}
	d.progress("running")
	if !d.cancelWindow(owner) {
		t.Fatal("owner failed to cancel task")
	}
	d.progress("late")
	if events != 1 {
		t.Fatalf("got %d progress events, want 1", events)
	}
}
