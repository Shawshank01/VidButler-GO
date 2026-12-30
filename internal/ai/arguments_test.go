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

func testMediaTools(r *media.Runner, c media.Context) []Tool {
	return mediaTools(r, c, nil, nil, 60000, "")
}

func TestFollowupUsesOnlyAnUnambiguousUserURL(t *testing.T) {
	var tool Tool
	for _, candidate := range testMediaTools(&media.Runner{}, media.Context{}) {
		if candidate.Name == "download_video" {
			tool = candidate
		}
	}
	history := []Message{{Role: "user", Text: "List formats for https://EXAMPLE.test:443"}, {Role: "user", Text: "Download in 2K"}}
	args, _ := normalizeArgs(tool, json.RawMessage(`{"format_code":"313+140","max_height":2560}`), history)
	if string(args) != `{"height":1440,"max_height":2560,"url":"https://example.test/"}` {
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
	history[1].Text = "Download 2K from the video with 313+140 views"
	args, _ = normalizeArgs(tool, json.RawMessage(`{"format_code":"313+140"}`), history)
	if strings.Contains(string(args), `"format_code"`) || !strings.Contains(string(args), `"height":1440`) {
		t.Fatal(string(args))
	}
	if _, err := tool.Prepare(args); err != nil {
		t.Fatal(err)
	}
}

func TestPreviousURLDistinguishesWrappingParentheses(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Read this (https://example.test/v).", "https://example.test/v"},
		{"Read this (https://example.test/a_(b)).", "https://example.test/a_(b)"},
		{"Read https://example.test/a)", "https://example.test/a)"},
		{"Read [this](https://example.test/a_(b))", "https://example.test/a_(b)"},
	} {
		history := []Message{{Role: "user", Text: tc.text}}
		if got := previousURL(history); got != tc.want || foreign(history, got) {
			t.Errorf("%q resolved to %q, want %q from the user", tc.text, got, tc.want)
		}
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

func TestLateCancellationPreservesAssistantReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var agent Agent
	provider := chatFunc(func(context.Context, []Message) (Message, error) {
		cancel()
		return Message{Text: "Here is the answer."}, nil
	})
	if _, err := agent.Turn(ctx, provider, nil, "What happened?", "never", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(agent.history) != 2 || agent.history[1].Role != "assistant" || agent.history[1].Text != "Here is the answer." {
		t.Fatalf("expected just the original assistant reply, got %+v", agent.history)
	}
}

func TestEmptyReplyRetriesOnce(t *testing.T) {
	var agent Agent
	attempts := 0
	provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
		attempts++
		if attempts == 1 {
			stream := newStream("gemini", nil)
			if err := stream.event([]byte(`{"type":"interaction.completed","interaction":{"id":"empty-interaction"}}`)); err != nil {
				t.Fatal(err)
			}
			return stream.finish()
		}
		if len(history) != 3 || history[1].Role != "assistant" || history[1].Interaction != "empty-interaction" ||
			history[2].Role != "user" || history[2].Text != emptyAnswerRetryPrompt {
			t.Fatal(history)
		}
		return Message{Text: "Here is the answer."}, nil
	})
	result, err := agent.Turn(t.Context(), provider, nil, "What formats are supported?", "risky", nil, nil)
	if err != nil || attempts != 2 || result.Steps != attempts || result.StoppedBecause != "done" || result.Text != "Here is the answer." {
		t.Fatal(result, attempts, err)
	}
	if len(agent.history) != 2 || agent.history[0].Text != "What formats are supported?" {
		t.Fatal(agent.history)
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
	if err != nil || !asked || !strings.Contains(reply.Text, "denied") {
		t.Fatal(reply, asked, err)
	}
}

func TestDeletePlaceholdersRequireAnInferredSelectionAndConfirmation(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "clip.mp4")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := testMediaTools(&media.Runner{}, media.Context{Folder: folder})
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
				if err != nil || asked != recoverFiles || !strings.Contains(got.Text, want) {
					t.Fatal(got, asked, err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}

func TestDeleteFilesRejectsNonStringEntriesBeforeConfirmation(t *testing.T) {
	for _, entry := range []string{`7`, `null`, `false`, `{}`, `[]`} {
		t.Run(entry, func(t *testing.T) {
			folder := t.TempDir()
			path := filepath.Join(folder, "clip.mp4")
			if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			tools := testMediaTools(&media.Runner{}, media.Context{Folder: folder})
			args := json.RawMessage(`{"files":["clip.mp4",` + entry + `]}`)
			provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
				last := history[len(history)-1]
				if last.Role == "user" {
					return Message{Calls: []Call{{"delete", "delete_files", args}}}, nil
				}
				return Message{Text: last.Text}, nil
			})
			var agent Agent
			result, err := agent.Turn(t.Context(), provider, tools, "Delete clip.mp4", "always", func(context.Context, Approval) <-chan bool {
				t.Fatal("an invalid file list reached confirmation")
				return nil
			}, nil)
			var failure fields
			if err != nil || json.Unmarshal([]byte(result.Text), &failure) != nil || failure["ok"] != false || failure["error"] != `"files[]" must be a string.` {
				t.Fatal(result, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
				t.Fatal(string(data), err)
			}
		})
	}
}

func TestMediaArgumentAliasesAndInference(t *testing.T) {
	tools := make(map[string]Tool)
	for _, tool := range testMediaTools(&media.Runner{}, media.Context{}) {
		tools[tool.Name] = tool
	}
	for _, tc := range []struct {
		tool, args, request, want string
	}{
		{"download_video", `{"url":null,"video":" https://example.test/clip ","maxHeight":"1080p"}`, "Save as WebM", `{"container":"webm","max_height":1080,"url":"https://example.test/clip"}`},
		{"download_video", `{}`, "Save 1920x1080 from https://example.test/a_(b)", `{"height":1080,"url":"https://example.test/a_(b)"}`},
		{"download_video", `{}`, "Exactly 720p MP4 from https://example.test/v", `{"container":"mp4","exact_height":true,"height":720,"url":"https://example.test/v"}`},
		{"download_video", `{"height":1080,"exact_height":true,"max_height":720}`, "Exactly 1080p, maximum 720 pixels from https://example.test/v", `{"exact_height":true,"height":1080,"max_height":720,"url":"https://example.test/v"}`},
		{"download_section", `{"media_type":"video","max_height":720}`, "Clip in 1080p, maximum 720 pixels from https://example.test/v", `{"container":"mp4","height":1080,"max_height":720,"media_type":"video","url":"https://example.test/v"}`},
		{"download_video", `{}`, "Save 137+140-0 from https://example.test/clip", `{"container":"mp4","format_code":"137+140-0","url":"https://example.test/clip"}`},
		{"extract_audio_from_file", `{"file":" ","filepath":"  Camera: clip.mp4 "}`, "Extract audio for my car stereo", `{"file":"Camera: clip.mp4","format":"mp3"}`},
		{"download_with_hardsub", `{"lang":"","subLanguage":"  en "}`, "Burn captions at the top in H.265 from https://example.test/clip", `{"codec":"hevc","lang":"en","position":"top","url":"https://example.test/clip"}`},
		{"download_subtitles", `{"url":" https://example.test/clip "}`, "download es-419 subtitles", `{"lang":"es-419","url":"https://example.test/clip"}`},
	} {
		history := []Message{{Role: "user", Text: tc.request}}
		got, _ := normalizeArgs(tools[tc.tool], json.RawMessage(tc.args), history)
		if string(got) != tc.want {
			t.Errorf("%s %s: got %s, want %s", tc.tool, tc.args, got, tc.want)
		}
	}
	history := []Message{{Role: "tool", Name: "list_subtitles", Text: `{"subtitles":[{"code":"en-US","name":"English (US)"}]}`}}
	for _, requested := range []string{"", "English"} {
		if got := knownSubtitle(history, requested, ""); got != "en-US" {
			t.Fatal(requested, got)
		}
	}
	if got := knownSubtitle([]Message{{Role: "assistant", Calls: []Call{{Name: "download_subtitles", Args: json.RawMessage(`{"lang":"fr"}`)}}}}, "", ""); got != "fr" {
		t.Fatal(got)
	}
}

func TestEmptyDeleteAndTranscriptValidationReachModel(t *testing.T) {
	tools := testMediaTools(&media.Runner{}, media.Context{Folder: t.TempDir()})
	url := "https://example.test/video"
	provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
		if history[len(history)-1].Role == "user" {
			return Message{Calls: []Call{
				{"delete", "delete_files", json.RawMessage(`{}`)},
				{"page", "get_video_transcript", json.RawMessage(`{"url":"` + url + `","page":0}`)},
			}}, nil
		}
		if result := history[len(history)-2].Text; !strings.Contains(result, "no files in the download folder") {
			t.Fatal(result)
		}
		if result := history[len(history)-1].Text; !strings.Contains(result, "must be an integer between 1 and") {
			t.Fatal(result)
		}
		return Message{Text: "done"}, nil
	})
	var agent Agent
	if _, err := agent.Turn(t.Context(), provider, tools, "Check "+url, "always", func(context.Context, Approval) <-chan bool {
		t.Fatal("confirmation requested for a no-op or invalid action")
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestStepLimitAndTruncatedToolResults(t *testing.T) {
	tool := Tool{Declaration: Declaration{Name: "fixture"}, Prepare: func(json.RawMessage) (Action, error) {
		return Action{Run: func(context.Context) (any, error) {
			return fields{"ok": true, "output": "start " + strings.Repeat("café ", 10000) + " end"}, nil
		}}, nil
	}}
	calls := 0
	provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
		if calls > 0 {
			data := history[len(history)-1].Text
			if len(data) > 30000 || !json.Valid([]byte(data)) || !strings.Contains(data, "start ") ||
				!strings.Contains(data, " end") || !strings.Contains(data, `"truncated":true`) {
				t.Fatal("expected a bounded result retaining both ends")
			}
		}
		calls++
		return Message{Calls: []Call{{"fixture", tool.Name, json.RawMessage(`{}`)}}}, nil
	})
	var agent Agent
	result, err := agent.Turn(t.Context(), provider, []Tool{tool}, "Read", "never", nil, nil)
	if err != nil || calls != 8 || result.Steps != calls || result.StoppedBecause != "max_steps" || !strings.Contains(result.Text, "stopped after 8 steps") {
		t.Fatal(result, calls, err)
	}
}
