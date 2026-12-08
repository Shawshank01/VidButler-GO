package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

func TestMediaToolSummariesReachRenderer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	bin := t.TempDir()
	for name, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --dump-single-json '*) printf '%s\n' '{"title":"Fixture video","duration":12.7,"duration_string":"0:13","subtitles":{"en":[{"name":"English"}]},"automatic_captions":{"en-orig":[{"name":"English (Original)"}]}}'; exit ;;
esac
printf 'WEBVTT\n\n00:01.000 --> 00:02.500\nCafé\n\n00:04.000 --> 00:06.000\nNext\n' > caption.en.vtt`,
		"ffprobe": `printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264","width":640,"height":480},{"codec_type":"audio","codec_name":"aac"}],"format":{"duration":"10"}}'`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	for i := range 51 {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("entry-%02d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "clip.mp4"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(folder, "subdir"), 0700); err != nil {
		t.Fatal(err)
	}
	const url = "https://example.test/video"
	calls := []Call{
		{"info", "get_online_video_info", json.RawMessage(`{"url":"` + url + `"}`)},
		{"subtitles", "list_subtitles", json.RawMessage(`{"url":"` + url + `"}`)},
		{"list", "list_downloads", json.RawMessage(`{}`)},
		{"probe", "get_local_media_info", json.RawMessage(`{"file":"  clip  "}`)},
		{"transcript", "get_video_transcript", json.RawMessage(`{"url":"` + url + `"}`)},
		{"page", "get_video_transcript", json.RawMessage(`{"url":"` + url + `","mode":"page","page":2}`)},
		{"delete", "delete_files", json.RawMessage(`{"files":["clip.mp4","missing.mp4","subdir","../outside.mp4",7]}`)},
	}
	expected := map[string]fields{
		"info":       {"title": "Fixture video"},
		"subtitles":  {"subtitle_count": 1},
		"list":       {"total_files": 52},
		"probe":      {"message": "640×480 · h264 · aac"},
		"transcript": {"from": "00:01.000", "through": "00:06.000"},
		"page":       {"from": "00:04.000", "through": "00:06.000"},
		"delete":     {"deleted_count": 1, "skipped_count": 4},
	}
	var modelResults map[string]string
	provider := chatFunc(func(_ context.Context, history []Message) (Message, error) {
		if history[len(history)-1].Role == "user" {
			return Message{Calls: calls}, nil
		}
		modelResults = make(map[string]string)
		for _, message := range history {
			if message.Role == "tool" {
				modelResults[message.ID] = message.Text
			}
		}
		return Message{Text: "done"}, nil
	})
	ctx := WithEvents(t.Context(), func(event map[string]any) {
		if event["type"] == "tool_result" {
			id := event["id"].(string)
			got, _ := event["result"].(fields)
			if event["ok"] != true || !maps.Equal(got, expected[id]) {
				t.Errorf("unexpected result for %s: %v", id, event)
			}
			delete(expected, id)
		}
	})
	var agent Agent
	tools := mediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder}, nil, nil, 17, "")
	if _, err := agent.Turn(ctx, provider, tools, "Check "+url, "never", nil, nil); err != nil || len(expected) != 0 {
		t.Fatal(expected, err)
	}
	var listed media.DownloadListing
	if err := json.Unmarshal([]byte(modelResults["list"]), &listed); err != nil || len(listed.Files) != 50 ||
		listed.Total != 52 || listed.Folder != folder || !strings.Contains(modelResults["list"], `"is_video":true`) ||
		!strings.Contains(modelResults["list"], `"size_mb":0`) {
		t.Fatal(modelResults["list"], err)
	}
	if !strings.Contains(modelResults["info"], `"duration":"0:13"`) ||
		!strings.Contains(modelResults["subtitles"], `"is_auto_generated":false`) ||
		strings.Contains(modelResults["subtitles"], "en-orig") {
		t.Fatal(modelResults["info"], modelResults["subtitles"])
	}
	if file := previousFile([]Message{{Role: "tool", Name: "get_local_media_info", Text: modelResults["probe"]}}, ""); file != "clip.mp4" {
		t.Fatal(file)
	}
	var deleted media.DeleteResult
	if err := json.Unmarshal([]byte(modelResults["delete"]), &deleted); err != nil ||
		!slices.Equal(deleted.Deleted, []string{"clip.mp4"}) || !slices.Equal(deleted.Skipped, []string{"missing.mp4 (not found)", "subdir (not a regular file)", "../outside.mp4 (invalid file name)", " (invalid file name)"}) {
		t.Fatal(deleted, err)
	}
	if _, err := os.Lstat(filepath.Join(folder, "clip.mp4")); !os.IsNotExist(err) {
		t.Fatal("expected clip.mp4 to be deleted", err)
	}
	if !strings.Contains(modelResults["transcript"], "Café") || !strings.Contains(modelResults["page"], "Next") ||
		!strings.Contains(modelResults["probe"], `"duration":"00:10"`) {
		t.Fatal(modelResults)
	}
}
