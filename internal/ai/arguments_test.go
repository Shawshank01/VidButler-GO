package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

func TestFollowupUsesOnlyAnUnambiguousUserURL(t *testing.T) {
	var tool Tool
	for _, candidate := range MediaTools(&media.Runner{}, media.Context{}) {
		if candidate.Name == "download_video" {
			tool = candidate
		}
	}
	history := []Message{{Role: "user", Text: "List formats for https://EXAMPLE.test:443"}, {Role: "user", Text: "Download in 2K"}}
	args, _ := normalizeArgs(tool, json.RawMessage(`{"format_code":"313+140","max_height":2560}`), history)
	if string(args) != `{"height":1440,"url":"https://example.test/"}` {
		t.Fatal(string(args))
	}
	if foreign(history, "https://example.test/") || !foreign(history, "https://example.test/?other=1") {
		t.Fatal("unexpected URL provenance")
	}
	history[1].Text = "Download one of https://first.test/ or https://second.test/"
	args, _ = normalizeArgs(tool, json.RawMessage(`{}`), history)
	if _, err := tool.Prepare(args); err == nil {
		t.Fatal("ambiguous URL was resolved")
	}
	history[1].Text = "Download 2K with format 313+140"
	args, _ = normalizeArgs(tool, json.RawMessage(`{}`), history)
	if !strings.Contains(string(args), `"format_code":"313+140"`) || !strings.Contains(string(args), `"height":1440`) {
		t.Fatal(string(args))
	}
}

type chatFunc func(context.Context, []Message) (Message, error)

func (f chatFunc) Chat(ctx context.Context, history []Message, _ []Declaration, _ func(string)) (Message, error) {
	return f(ctx, history)
}

func TestInterruptedTurnKeepsCompletedToolResults(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var agent Agent
	tool := Tool{Declaration: Declaration{Name: "save"}, Prepare: func(json.RawMessage) (Action, error) {
		return Action{Run: func(context.Context) (any, error) {
			cancel()
			return []string{"saved.mp4"}, nil
		}}, nil
	}}
	provider := chatFunc(func(context.Context, []Message) (Message, error) {
		return Message{Calls: []Call{{"finished", tool.Name, json.RawMessage(`{}`)}, {"pending", tool.Name, json.RawMessage(`{}`)}}}, nil
	})
	if _, err := agent.Turn(ctx, provider, []Tool{tool}, "save both", "never", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	provider = chatFunc(func(_ context.Context, history []Message) (Message, error) {
		if len(history) != 6 || history[2].ID != "finished" || !strings.Contains(history[2].Text, "saved.mp4") || history[3].ID != "pending" || !strings.Contains(history[3].Text, "stopped") {
			t.Fatal(history)
		}
		return Message{Text: "One file saved."}, nil
	})
	if _, err := agent.Turn(t.Context(), provider, []Tool{tool}, "What was saved?", "never", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyReplyRetriesOnce(t *testing.T) {
	var agent Agent
	attempts := 0
	provider := chatFunc(func(context.Context, []Message) (Message, error) {
		attempts++
		if attempts == 1 {
			return Message{}, emptyReply
		}
		return Message{Text: "Here is the answer."}, nil
	})
	text, err := agent.Turn(t.Context(), provider, nil, "What formats are supported?", "risky", nil, nil)
	if err != nil || attempts != 2 || text != "Here is the answer." {
		t.Fatal(text, attempts, err)
	}
}
