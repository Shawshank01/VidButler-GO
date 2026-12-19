package ai

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

func TestMacCookieGuidance(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS guidance")
	}
	const url = "https://example.test/video"
	for _, tc := range []struct {
		name, diagnostic, guidance string
		mixed                      bool
		calls                      int
	}{
		{"missing cookies", "could not find Brave cookies database at /private/cookies", "macOS may be blocking access", false, 1},
		{"permission denied", "cannot read Brave cookies: Operation not permitted: /private/cookies", "macOS is blocking access", false, 1},
		{"mixed tool results", "could not find Brave cookies database at /private/cookies", "macOS may be blocking access", true, 2},
		{"unrelated permission error", "failed to save video: Permission denied", "", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\nprintf '%s\\n' 'ERROR: " + tc.diagnostic + "' >&2\nexit 1\n"
			if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var lastText string
			ctx := WithEvents(t.Context(), func(event map[string]any) {
				if event["type"] == "assistant_text" {
					lastText, _ = event["text"].(string)
				}
				if event["type"] == "tool_result" && event["id"] == "cookies" && tc.guidance != "" {
					result := event["result"].(fields)
					if result["error"] != "Could not read Brave cookies." || event["ok"] != false {
						t.Error(event)
					}
				}
			})
			calls := 0
			provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
				calls++
				if calls == 1 {
					tools := []Call{{"cookies", "list_formats", json.RawMessage(`{"url":"` + url + `"}`)}}
					if tc.mixed {
						tools = append(tools, Call{"list", "list_downloads", json.RawMessage(`{}`)})
					}
					return Message{Calls: tools}, nil
				}
				return Message{Text: "Other result."}, nil
			})
			var agent Agent
			tools := testMediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: t.TempDir(), Browser: "brave"})
			result, err := agent.Turn(ctx, provider, tools, "Check "+url, "never", nil, nil)
			reply := result.Text
			if err != nil || calls != tc.calls || strings.Contains(reply, "/private/cookies") {
				t.Fatal(reply, calls, err)
			}
			if tc.guidance != "" && (!strings.Contains(reply, tc.guidance) || !strings.Contains(reply, "Files & Folders") ||
				!strings.Contains(reply, "Full Disk Access") || lastText != reply || agent.history[len(agent.history)-1].Text != reply) {
				t.Fatal(reply, lastText)
			}
			if (tc.mixed || tc.guidance == "") && !strings.Contains(reply, "Other result.") {
				t.Fatal(reply)
			}
		})
	}
}
