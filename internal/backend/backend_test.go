package backend

import (
	"context"
	"encoding/json"
	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfiguredTurn(t *testing.T) {
	b := New(t.TempDir(), "")
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "record.mp4"), nil, 0600)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/chat" {
			t.Error(r.URL.Path)
		}
		var req struct {
			Messages []struct{ Role, Content string }
			Tools    []any
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) != 15 {
			t.Error("wrong request")
		}
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "user" {
			w.Write([]byte(`{"message":{"tool_calls":[{"function":{"name":"list_downloads","arguments":{}}}]},"done":true}`))
			return
		}
		if !strings.Contains(last.Content, "record.mp4") {
			t.Error("missing tool result")
		}
		w.Write([]byte(`{"message":{"content":"Found the file."},"done":true}`))
	}))
	defer server.Close()
	if e := b.Preferences.Update(func(p *settings.Preferences) error {
		p.Provider = "ollama"
		p.Folder = folder
		p.Confirm = "always"
		p.Configs["ollama"] = settings.Config{BaseURL: server.URL}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	var streamed strings.Builder
	reply, e := b.Send(t.Context(), "List my downloads", func(_ context.Context, a ai.Approval) <-chan bool {
		ch := make(chan bool, 1)
		ch <- a.Name == "list_downloads"
		return ch
	}, func(s string) { streamed.WriteString(s) })
	if e != nil || requests != 2 || reply != streamed.String() || reply != "Found the file." {
		t.Fatal(requests, reply, e)
	}
}
