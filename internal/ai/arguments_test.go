package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestConversionResultReachesModelAndRenderer(t *testing.T) {
	r := media.ConversionResult{
		File: "finished.mp4", Files: []string{"finished.mp4"}, Message: "Saved as finished.mp4",
		Temporary: []string{"source.mkv", "cover.jpg"}, Existing: []string{"source.mkv", "cover.jpg"},
	}
	tool := Tool{Declaration: Declaration{Name: "reencode_mp4"}, Prepare: func(json.RawMessage) (Action, error) {
		return Action{Run: func(context.Context) (any, error) { return r, nil }}, nil
	}}
	var payload map[string]any
	ctx := WithEvents(t.Context(), func(event map[string]any) {
		if event["type"] == "tool_result" {
			payload, _ = event["result"].(map[string]any)
		}
	})
	provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
		if history[len(history)-1].Role == "user" {
			return Message{Calls: []Call{{"conversion", tool.Name, json.RawMessage(`{}`)}}}, nil
		}
		var result media.ConversionResult
		if err := json.Unmarshal([]byte(history[len(history)-1].Text), &result); err != nil ||
			result.File != r.File || !slices.Equal(result.Temporary, r.Temporary) || !slices.Equal(result.Existing, r.Existing) {
			t.Fatal(result, err)
		}
		return Message{Text: r.Message}, nil
	})
	var agent Agent
	if _, err := agent.Turn(ctx, provider, []Tool{tool}, "Re-encode the video", "never", nil, nil); err != nil {
		t.Fatal(err)
	}
	files, _ := payload["files"].([]string)
	existing, _ := payload["existing_files"].([]string)
	temporary, _ := payload["temporary_files"].([]string)
	if payload["message"] != r.Message || !slices.Equal(files, r.Files) || !slices.Equal(existing, r.Existing) || !slices.Equal(temporary, r.Temporary) {
		t.Fatal(payload)
	}
}

func TestConversionCleanupKeepsExistingFilesAndRequiresConfirmation(t *testing.T) {
	history := []Message{
		{Role: "user", Text: "Burn subtitles"},
		{Role: "tool", Name: "download_with_hardsub", Text: `{"files":["finished.mp4"],"temporary_files":["new.vtt","old.mp4"],"existing_files":["old.mp4"]}`},
	}
	if got := cleanupFiles(history, "delete the temporary files"); !slices.Equal(got, []string{"new.vtt"}) {
		t.Fatal(got)
	}
	reencode := Message{Role: "tool", Name: "reencode_mp4", Text: `{"files":["converted.mp4"],"temporary_files":["unconverted.mkv"],"existing_files":["unconverted.mkv"]}`}
	if got := cleanupFiles(append(history, reencode), "clean up the temporary files"); len(got) != 0 {
		t.Fatal(got)
	}
	tool := Tool{Declaration: Declaration{Name: "delete_files"}, Prepare: func(json.RawMessage) (Action, error) {
		return Action{Risky: true, Run: func(context.Context) (any, error) {
			t.Fatal("conversion cleanup ran without approval")
			return nil, nil
		}}, nil
	}}
	provider := chatFunc(func(_ context.Context, h []Message) (Message, error) {
		if h[len(h)-1].Role == "user" {
			return Message{Calls: []Call{{"delete", tool.Name, json.RawMessage(`{"files":["new.vtt"]}`)}}}, nil
		}
		return Message{Text: h[len(h)-1].Text}, nil
	})
	agent := Agent{history: history}
	asked := false
	reply, err := agent.Turn(t.Context(), provider, []Tool{tool}, "Delete new.vtt", "never", func(_ context.Context, a Approval) <-chan bool {
		asked = true
		answer := make(chan bool, 1)
		answer <- false
		return answer
	}, nil)
	if err != nil || !asked || !strings.Contains(reply, "denied") {
		t.Fatal(reply, asked, err)
	}
}

func TestDeletePlaceholdersRequireAnInferredSelectionAndConfirmation(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "clip.mp4")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := MediaTools(&media.Runner{}, media.Context{Folder: folder})
	for _, args := range []string{
		`{}`, `{"files":[]}`, `{"files":"all"}`, `{"files":"*"}`,
		`{"files":["ALL"]}`, `{"files":[" * "]}`, `{"file":"all"}`,
	} {
		t.Run(args, func(t *testing.T) {
			provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
				if history[len(history)-1].Role == "user" {
					return Message{Calls: []Call{{"delete", "delete_files", json.RawMessage(args)}}}, nil
				}
				return Message{Text: history[len(history)-1].Text}, nil
			})
			history := []Message{{Role: "tool", Name: "list_downloads", Text: `[{"name":"clip.mp4"}]`}}
			for _, request := range []string{"Delete all files", "Show my downloads"} {
				recoverFiles := request == "Delete all files"
				asked := false
				agent := Agent{history: slices.Clone(history)}
				got, err := agent.Turn(t.Context(), provider, tools, request, "never", func(_ context.Context, a Approval) <-chan bool {
					asked = true
					if string(a.Args) != `{"files":["clip.mp4"]}` {
						t.Fatalf("unexpected approval args: %s", a.Args)
					}
					denied := make(chan bool, 1)
					denied <- false
					return denied
				}, nil)
				want := errDeleteSelection.Error()
				if recoverFiles {
					want = "denied"
				}
				if err != nil || asked != recoverFiles || !strings.Contains(got, want) {
					t.Fatal(got, asked, err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}
