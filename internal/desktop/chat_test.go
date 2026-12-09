package desktop

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type chatTestWindow struct{ queryTestWindow }

func (chatTestWindow) DispatchWailsEvent(*application.CustomEvent) {}

func TestChatReturnsBusyFailure(t *testing.T) {
	d := &Desktop{}
	ctx := context.WithValue(t.Context(), application.WindowKey, queryTestWindow{id: 1})
	_, _, finish, err := d.begin(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	result, err := d.Chat(ctx, "Hello")
	failure, _ := result["error"].(view)
	if err != nil || result["ok"] != false || failure["kind"] != "busy" || failure["message"] == "" {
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
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), application.WindowKey, chatTestWindow{queryTestWindow{id: 1}}))
			defer cancel()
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
			text, _ := result["text"].(string)
			if err != nil || result["ok"] != true || result["stoppedBecause"] != tc.reason || result["steps"] != tc.steps || !strings.Contains(text, tc.wantText) {
				t.Fatal(result, err)
			}
		})
	}
}
