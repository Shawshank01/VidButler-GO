package ai

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

type Call struct {
	ID, Name string
	Args     json.RawMessage
}
type Message struct {
	Role, Text, ID, Name string
	Calls                []Call
	Native               json.RawMessage
	Interaction          string
}
type Declaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}
type Provider interface {
	Chat(context.Context, []Message, []Declaration, func(string)) (Message, error)
}
type Action struct {
	URL   string
	Risky bool
	Run   func(context.Context) (any, error)
}
type Tool struct {
	Declaration
	Prepare func(json.RawMessage) (Action, error)
}
type Approval struct {
	Name, URL string
	Args      json.RawMessage
	Foreign   bool
	Risky     bool
}
type Confirm func(context.Context, Approval) <-chan bool
type Agent struct {
	mu      sync.Mutex
	history []Message
}

var urls = regexp.MustCompile("(?i)https?://[^\\s<>\"'`]+")

func foreign(history []Message, url string) bool {
	if url == "" {
		return false
	}
	for _, m := range history {
		if m.Role != "user" {
			continue
		}
		for _, u := range urls.FindAllString(m.Text, -1) {
			if u == url || strings.TrimRight(u, ".,;:!?)]}") == url {
				return false
			}
		}
	}
	return true
}
func (a *Agent) Reset() { a.mu.Lock(); defer a.mu.Unlock(); a.history = nil }

// A turn owns its provider requests and media calls through ctx. Only complete turns enter history.
func (a *Agent) Turn(ctx context.Context, p Provider, tools []Tool, prompt, mode string, confirm Confirm, delta func(string)) (string, error) {
	if !a.mu.TryLock() {
		return "", errors.New("chat is busy")
	}
	defer a.mu.Unlock()
	if strings.TrimSpace(prompt) == "" || utf8.RuneCountInString(prompt) > 4000 {
		return "", errors.New("invalid message length")
	}
	if mode != "always" && mode != "never" && mode != "risky" {
		return "", errors.New("invalid confirmation mode")
	}
	history := append(append([]Message(nil), a.history...), Message{Role: "user", Text: prompt})
	registry := map[string]Tool{}
	var declarations []Declaration
	for _, t := range tools {
		registry[t.Name] = t
		declarations = append(declarations, t.Declaration)
	}
	for step := 0; step < 8; step++ {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		reply, e := p.Chat(ctx, history, declarations, delta)
		if e != nil {
			return "", e
		}
		reply.Role = "assistant"
		history = append(history, reply)
		if len(reply.Calls) > 0 && reply.Text != "" {
			event(ctx, map[string]any{"type": "assistant_text", "text": reply.Text})
		}
		if len(reply.Calls) == 0 {
			if e := ctx.Err(); e != nil {
				return "", e
			}
			for len(history) > 40 {
				history = history[1:]
				for len(history) > 0 && history[0].Role != "user" {
					history = history[1:]
				}
			}
			a.history = history
			return reply.Text, nil
		}
		for _, call := range reply.Calls {
			result := any(map[string]string{"error": "unknown tool"})
			if t, ok := registry[call.Name]; ok {
				action, e := t.Prepare(call.Args)
				if e != nil {
					result = map[string]string{"error": "invalid arguments"}
				} else {
					foreignURL := foreign(history, action.URL)
					allowed := true
					if mode == "always" || (mode == "risky" && (action.Risky || foreignURL)) {
						allowed = false
						if confirm != nil {
							wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
							select {
							case allowed = <-confirm(wait, Approval{call.Name, action.URL, call.Args, foreignURL, action.Risky}):
							case <-wait.Done():
							}
							cancel()
						}
					}
					if e := ctx.Err(); e != nil {
						return "", e
					}
					if allowed {
						event(ctx, map[string]any{"type": "tool_start", "id": call.ID, "name": call.Name, "description": call.Name})
						result, e = action.Run(ctx)
						payload := map[string]any{}
						switch v := result.(type) {
						case string:
							if call.Name != "get_video_transcript" {
								payload["message"] = v
							}
						case []string:
							payload["files"] = v
						}
						if e != nil {
							switch {
							case errors.Is(e, media.ErrSubtitleUnavailable):
								payload = map[string]any{"error": media.ErrSubtitleUnavailable.Error(), "errorKind": "subtitle_unavailable"}
								result = payload
							case errors.Is(e, media.ErrSubtitleNotSaved):
								payload = map[string]any{"error": media.ErrSubtitleNotSaved.Error()}
								result = payload
							default:
								result = map[string]string{"error": "media operation failed"}
							}
						}
						event(ctx, map[string]any{"type": "tool_result", "id": call.ID, "name": call.Name, "ok": e == nil, "cancelled": ctx.Err() != nil, "result": payload})
					} else {
						event(ctx, map[string]any{"type": "tool_denied", "id": call.ID, "name": call.Name, "description": call.Name})
						result = map[string]string{"error": "permission denied"}
					}
				}
			}
			data, e := json.Marshal(result)
			if e != nil {
				return "", e
			}
			limit := 30000
			if call.Name == "get_video_transcript" {
				limit = 2*60000 + 1024
			}
			if len(data) > limit {
				data = []byte(`{"error":"tool output exceeded limit"}`)
			}
			history = append(history, Message{Role: "tool", ID: call.ID, Name: call.Name, Text: string(data)})
		}
	}
	return "", errors.New("tool step limit reached")
}
