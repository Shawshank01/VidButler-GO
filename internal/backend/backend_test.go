package backend

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendValidatesSavedMediaContextBeforeCallingProvider(t *testing.T) {
	requests := make(chan struct{}, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests <- struct{}{}
		io.WriteString(w, `{"message":{"content":"Ready."},"done":true}`)
	}))
	defer server.Close()
	directory := t.TempDir()
	file := filepath.Join(directory, "file.mp4")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, folder, field string
		proxy               bool
	}{
		{"removed folder", filepath.Join(directory, "missing"), "folder", false},
		{"regular file", file, "folder", false},
		{"missing proxy address", directory, "", true},
		{"empty folder for chat", "", "", false},
		{"existing folder", directory, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New(t.TempDir(), "")
			if err := b.Preferences.Update(func(p *settings.Preferences) error {
				p.Provider = "ollama"
				p.Configs["ollama"] = settings.Config{BaseURL: server.URL}
				p.Folder, p.ProxyEnabled = tc.folder, tc.proxy
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			reply, err := b.Send(t.Context(), "Hello", nil, nil)
			if tc.field != "" {
				var invalid *settings.ContextError
				if !errors.As(err, &invalid) || invalid.Field != tc.field || len(requests) != 0 {
					t.Fatal(reply, err)
				}
			} else if err != nil || reply.Text != "Ready." || len(requests) != 1 {
				t.Fatal(reply, err)
			} else {
				<-requests
			}
		})
	}
}

func TestChatSwitchRetainsCompletedWorkOnlyWithTheRightDestination(t *testing.T) {
	b := New(t.TempDir(), "")
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "record.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	firstRequests, secondRequests := make(chan string, 5), make(chan string, 5)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		firstRequests <- string(body)
		switch {
		case strings.Contains(string(body), `"role":"tool"`):
			w.WriteHeader(429)
		case strings.Contains(string(body), "List my files") && !strings.Contains(string(body), "Previous tool result"):
			io.WriteString(w, `{"message":{"tool_calls":[{"function":{"name":"list_downloads","arguments":{}}}]},"done":true}`)
		default:
			io.WriteString(w, `{"message":{"content":"Ready."},"done":true}`)
		}
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		secondRequests <- string(body)
		io.WriteString(w, `{"message":{"content":"Ready."},"done":true}`)
	}))
	defer second.Close()
	config := func(server, model string) func(*settings.Preferences) error {
		return func(p *settings.Preferences) error {
			p.Provider = "ollama"
			p.Folder = folder
			p.Configs["ollama"] = settings.Config{BaseURL: server, Model: model}
			return nil
		}
	}
	if err := b.UpdateAI(config(first.URL, "first"), "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(t.Context(), "List my files", nil, nil); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatal(err)
	}
	<-firstRequests
	<-firstRequests
	if err := b.UpdateAI(config(first.URL+"/", "second"), "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(t.Context(), "What did you find?", nil, nil); err != nil {
		t.Fatal(err)
	}
	replay := <-firstRequests
	if !strings.Contains(replay, `"model":"second"`) || !strings.Contains(replay, "Previous tool result") || !strings.Contains(replay, "record.mp4") || strings.Contains(replay, `"tool_calls"`) {
		t.Fatal(replay)
	}
	var choice *HistoryChoiceRequired
	if err := b.UpdateAI(config(second.URL, "third"), "", ""); !errors.As(err, &choice) || choice.Server != second.URL {
		t.Fatal(err)
	}
	if saved, err := b.Preferences.Read(); err != nil || saved.Configs["ollama"].BaseURL != first.URL+"/" {
		t.Fatal(saved, err)
	}
	if err := b.UpdateAI(config(second.URL, "third"), "continue", "unrelated destination"); !errors.As(err, &choice) {
		t.Fatal(err)
	}
	if err := b.UpdateAI(config(second.URL, "third"), "continue", choice.Target); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(t.Context(), "Continue here", nil, nil); err != nil {
		t.Fatal(err)
	}
	if replay := <-secondRequests; !strings.Contains(replay, "record.mp4") || strings.Contains(replay, `"tool_calls"`) {
		t.Fatal(replay)
	}
	// Changes made outside the settings action cannot transfer history.
	if err := b.Preferences.Update(config(first.URL, "new")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(t.Context(), "Do not forward", nil, nil); !errors.As(err, &choice) || len(firstRequests) != 0 {
		t.Fatal(err)
	}
	if err := b.UpdateAI(config(first.URL, "new"), "fresh", choice.Target); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(t.Context(), "Start over", nil, nil); err != nil {
		t.Fatal(err)
	}
	if replay := <-firstRequests; strings.Contains(replay, "List my files") || strings.Contains(replay, "record.mp4") {
		t.Fatal(replay)
	}
}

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
	if e != nil || requests != 2 || reply.Text != streamed.String() || reply.Text != "Found the file." {
		t.Fatal(requests, reply, e)
	}
}
