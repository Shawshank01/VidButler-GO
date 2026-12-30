package ai

import (
	"context"
	"encoding/json"
	"errors"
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
  *' --dump-'*' https://example.test/no-duration-string '*) printf '%s\n' '{"title":"Fallback fixture","duration":12.7}'; exit ;;
  *' --dump-json '*|*' --dump-single-json '*) printf '%s\n' '{"title":"Fixture video","duration":12.7,"duration_string":"0:13","subtitles":{"en":[{"name":"English"}]},"automatic_captions":{"en-orig":[{"name":"English (Original)"}]}}'; exit ;;
esac
printf 'WEBVTT\n\n00:01.000 --> 00:00:07.500\nCafé\n\n00:04.000 --> 00:06.000\nNext\n' > caption.en.vtt`,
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
		{"delete", "delete_files", json.RawMessage(`{"files":["clip.mp4","missing.mp4","subdir","../outside.mp4"]}`)},
	}
	expected := map[string]fields{
		"info":          {"title": "Fixture video"},
		"info-fallback": {"title": "Fallback fixture"},
		"subtitles":     {"subtitle_count": 1},
		"list":          {"total_files": 52},
		"probe":         {"message": "640×480 · h264 · aac"},
		"transcript":    {"from": "00:01.000", "through": "00:00:07.500"},
		"page":          {"from": "00:04.000", "through": "00:06.000"},
		"delete":        {"deleted_count": 1, "skipped_count": 3},
	}
	calls = append(calls, Call{"info-fallback", "get_online_video_info", json.RawMessage(`{"url":"https://example.test/no-duration-string"}`)})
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
	tools := mediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder}, nil, nil, 30, "")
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
		!strings.Contains(modelResults["info-fallback"], `"duration":"00:13"`) ||
		!strings.Contains(modelResults["subtitles"], `"is_auto_generated":false`) ||
		strings.Contains(modelResults["subtitles"], "en-orig") {
		t.Fatal(modelResults["info"], modelResults["subtitles"])
	}
	if file := previousFile([]Message{{Role: "tool", Name: "get_local_media_info", Text: modelResults["probe"]}}, ""); file != "clip.mp4" {
		t.Fatal(file)
	}
	var deleted media.DeleteResult
	if err := json.Unmarshal([]byte(modelResults["delete"]), &deleted); err != nil ||
		!slices.Equal(deleted.Deleted, []string{"clip.mp4"}) || !slices.Equal(deleted.Skipped, []string{"missing.mp4 (not found)", "subdir (not a regular file)", "../outside.mp4 (invalid file name)"}) {
		t.Fatal(deleted, err)
	}
	if _, err := os.Lstat(filepath.Join(folder, "clip.mp4")); !os.IsNotExist(err) {
		t.Fatal("expected clip.mp4 to be deleted", err)
	}
	if !strings.Contains(modelResults["transcript"], "[00:01.000–00:00:07.500] Café") || !strings.Contains(modelResults["page"], "[00:04.000–00:06.000] Next") ||
		!strings.Contains(modelResults["probe"], `"duration":"00:10"`) {
		t.Fatal(modelResults)
	}
}

func TestMediaToolRequirementsAndEarlyValidation(t *testing.T) {
	tools := make(map[string]Tool)
	for _, tool := range testMediaTools(&media.Runner{}, media.Context{Folder: t.TempDir()}) {
		tools[tool.Name] = tool
	}
	for _, name := range []string{"get_local_media_info", "reencode_mp4", "extract_audio_from_file", "delete_files"} {
		key := "file"
		if name == "delete_files" {
			key = "files"
		}
		if required, _ := tools[name].Parameters["required"].([]string); !slices.Equal(required, []string{key}) {
			t.Errorf("%s required: %v", name, required)
		}
		action, err := tools[name].Prepare(json.RawMessage(`{}`))
		if name == "reencode_mp4" && err == nil || name != "reencode_mp4" && err != nil {
			t.Errorf("%s Prepare({}): %v", name, err)
		}
		if name == "delete_files" && action.Immediate == nil {
			t.Error("empty delete selection did not reach its fallback")
		}
	}
	const url = `"url":"https://example.test/v"`
	for _, name := range []string{"download_subtitles", "download_with_hardsub", "get_video_transcript", "download_video"} {
		key := "lang"
		if name == "download_video" {
			key = "format_code"
		}
		args := json.RawMessage(fmt.Sprintf(`{%s,%q:"--invalid"}`, url, key))
		var validation media.ValidationError
		if _, err := tools[name].Prepare(args); !errors.As(err, &validation) || !strings.Contains(string(validation), key) {
			t.Errorf("%s: expected validation for %s, got %v", name, key, err)
		}
	}
}

func TestToolResultDefensiveBounds(t *testing.T) {
	width, height := 640, 0
	info := media.LocalInfo{File: "clip.mp4", Video: map[string]any{"width": &width, "height": &height, "codec": "h264"}}
	if summary := localMediaSummary(info); summary != "h264" {
		t.Fatal(summary)
	}
	data, _ := json.Marshal(strings.Repeat("café ", 200))
	for _, limit := range []int{2, 20, 50, 100, 301} {
		result := shapeResult(data, limit)
		if len(result) > limit || !json.Valid(result) {
			t.Errorf("limit %d: %s", limit, result)
		}
	}
	if result := shapeResult(data, 0); len(result) != 0 {
		t.Fatal(result)
	}
	if utf8Suffix("é", 1) != "" || utf8Suffix("é", 0) != "" || utf8Suffix("é", 10) != "é" ||
		utf8Prefix("é", 1) != "" || utf8Prefix("é", 10) != "é" {
		t.Fatal("UTF-8 slice crossed a rune boundary")
	}
}

func TestTranscriptProviderFailureEndsTurnAfterToolResult(t *testing.T) {
	for _, status := range []int{401, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			original := &ProviderHTTPError{Status: status}
			tool := Tool{Declaration: Declaration{Name: "get_video_transcript"}, Prepare: func(json.RawMessage) (Action, error) {
				return Action{Run: func(context.Context) (any, error) {
					return nil, fmt.Errorf("caption notes: %w", original)
				}}, nil
			}}
			modelCalls := 0
			provider := chatFunc(func(context.Context, []Message) (Message, error) {
				modelCalls++
				return Message{Calls: []Call{
					{"transcript", tool.Name, json.RawMessage(`{}`)},
					{"pending", tool.Name, json.RawMessage(`{}`)},
				}}, nil
			})
			var result fields
			ctx := WithEvents(t.Context(), func(event fields) {
				if event["type"] == "tool_result" {
					if event["id"] != "transcript" || event["ok"] != false {
						t.Errorf("unexpected tool result: %v", event)
					}
					result, _ = event["result"].(fields)
				}
			})
			var agent Agent
			_, err := agent.Turn(ctx, provider, []Tool{tool}, "Summarize", "never", nil, nil)
			if !errors.Is(err, original) || modelCalls != 1 || result["error"] != "Could not summarize the complete caption track." {
				t.Fatal(err, modelCalls, result)
			}
			if len(agent.history) != 5 || agent.history[2].ID != "transcript" || agent.history[3].ID != "pending" {
				t.Fatal(agent.history)
			}
		})
	}
}

func TestAIPlaylistChoice(t *testing.T) {
	for name, link := range map[string]string{
		"youtube": "https://www.youtube.com/playlist?list=PLaL5TESB8RD0",
		"album":   "https://music.example.test/42",
	} {
		t.Run(name, func(t *testing.T) { checkPlaylistChoice(t, link) })
	}
}

func checkPlaylistChoice(t *testing.T, link string) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixture")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case " $* " in
 *' --flat-playlist '*' https://music.example.test/single '*) echo '{"_type":"video","title":"Single","playlist_count":8}' ;;
 *' --flat-playlist '*) echo '{"_type":"playlist","title":"Mix","playlist_count":29,"entries":[{"title":"First","live_status":"is_upcoming"},{"id":"second","url":"https://music.example.test/signed","title":"Second","duration":75},{"webpage_url":"https://music.example.test/third","title":"Third"}]}' ;;
 *' --dump-json '*) echo 'ERROR: video unavailable' >&2; exit 1 ;;
 *' --yes-playlist '*) echo saved > all.mp4 ;;
 *' --playlist-items 1,3 '*) echo saved > subset.mp4 ;;
 *' --playlist-items 1 '*) echo saved > first.mp4 ;;
 *) exit 2 ;;
esac`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	args := `{"url":"` + link + `"}`
	tools := testMediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: t.TempDir()})
	run := func(ctx context.Context, name string) (any, error) {
		for _, tool := range tools {
			if tool.Name == name {
				action, err := tool.Prepare(json.RawMessage(args))
				if err != nil {
					t.Fatal(err)
				}
				return action.Run(ctx)
			}
		}
		t.Fatal(name)
		return nil, nil
	}
	info, err := run(t.Context(), "get_online_video_info")
	if err != nil {
		t.Fatal(err)
	}
	data, summary := splitToolResult("get_online_video_info", info)
	if data.(fields)["playlist_count"] != 29 || summary["title"] != "Mix" {
		t.Fatal(data, summary)
	}
	entries, ok := summary["entries"].([]media.PlaylistEntry)
	if !ok || len(entries) != 3 || !entries[0].Upcoming || entries[1].Index != 2 || entries[1].Duration != "01:15" || summary["playlist_count"] != 29 || summary["known_total"] != true {
		t.Fatalf("incomplete playlist preview: %+v", summary)
	}
	encoded, err := json.Marshal(summary)
	if err != nil || strings.Contains(string(encoded), "music.example.test") {
		t.Fatalf("unexpected entry URLs in preview: %s (%v)", encoded, err)
	}
	for _, tool := range tools {
		if tool.Name != "download_audio" {
			continue
		}
		single, err := tool.Prepare(json.RawMessage(`{"url":"https://music.example.test/single","playlist_items":[2]}`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := single.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "requires a playlist URL") {
			t.Fatalf("expected a single-video selection error, got %v", err)
		}
		prepare := func(items string) (Action, error) {
			return tool.Prepare(json.RawMessage(args[:len(args)-1] + `,"playlist_items":` + items + "}"))
		}
		for _, invalid := range []string{"[]", "[1,1]", "[0]", "[101]", "[1.5]"} {
			if _, err := prepare(invalid); err == nil {
				t.Fatal(invalid)
			}
		}
		action, err := prepare("[2,3]")
		if err != nil || !action.Risky {
			t.Fatal(err)
		}
		ctx := WithPlaylistConfirm(t.Context(), func(p media.PlaylistPrompt) (media.PlaylistChoice, error) {
			if !slices.Equal(p.Selected, []int{2, 3}) || p.Entries[1].Title != "Second" {
				t.Fatal(p)
			}
			return "[1,3]", nil
		})
		result, err := action.Run(ctx)
		if err != nil || !slices.Equal(result.(media.DownloadResult).Files, []string{"subset.mp4"}) {
			t.Fatal(result, err)
		}
		confirmed := result.(media.DownloadResult).ConfirmedPlaylist
		if confirmed == nil || !confirmed.Covers(link) || !confirmed.Covers("https://music.example.test/signed") || !confirmed.Covers("https://music.example.test/third") || confirmed.Covers("https://music.example.test/other") {
			t.Fatal("confirmed selection must cover selected and deselected entry URLs only")
		}
		if link == "https://music.example.test/42" && confirmed.Covers("https://youtu.be/second") {
			t.Fatal("unrelated YouTube ID matched album entry")
		}
	}
	for _, choice := range []media.PlaylistChoice{media.PlaylistCancel, media.PlaylistFirst, media.PlaylistAll} {
		calls := 0
		ctx := WithPlaylistConfirm(t.Context(), func(p media.PlaylistPrompt) (media.PlaylistChoice, error) {
			calls++
			if p.Count != 29 || !p.KnownTotal || p.Title != "Mix" {
				t.Fatal(p)
			}
			return choice, nil
		})
		result, err := run(ctx, "download_video")
		if calls != 1 {
			t.Fatal(calls)
		}
		if choice == media.PlaylistCancel {
			if !errors.Is(err, media.ErrPlaylistCancelled) {
				t.Fatal(err)
			}
		} else if err != nil || !slices.Equal(result.(media.DownloadResult).Files, []string{string(choice) + ".mp4"}) {
			t.Fatal(result, err)
		}
	}
}

func TestPlaylistApprovalRouting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixture")
	}
	const url = "https://www.youtube.com/playlist?list=PLtracks"
	const script = `#!/bin/sh
case " $* " in
 *' --flat-playlist '*)
   echo inspect >> "$TRACE"
   echo "$PREVIEW" ;;
 *' --playlist-items 2,5 '*) echo subset >> "$TRACE"; echo saved > subset.mp4 ;;
 *) echo download >> "$TRACE"; echo saved > track.mp4 ;;
esac`
	for _, tc := range []struct {
		name, mode, kind, options                        string
		foreign, single, noPicker, deny, cancel, invalid bool
		want                                             string
		selected                                         []int
	}{
		{name: "video with both playlist options", mode: "risky", kind: "download_video", options: `"playlist":true,"playlist_items":[2,5]`, selected: []int{2, 5}, want: "inspect picker subset"},
		{name: "audio with both playlist options", mode: "risky", kind: "download_audio", options: `"playlist":true,"playlist_items":[2,5]`, selected: []int{2, 5}, want: "inspect picker subset"},
		{name: "selected tracks", mode: "risky", kind: "download_video", options: `"playlist_items":[2,1]`, want: "inspect picker download"},
		{name: "whole playlist", mode: "risky", kind: "download_audio", options: `"playlist":true`, want: "inspect picker download"},
		{name: "cancel", mode: "risky", cancel: true, want: "inspect picker"},
		{name: "always", mode: "always", want: "approve inspect picker download"},
		{name: "unfamiliar", mode: "risky", foreign: true, want: "approve inspect picker download"},
		{name: "unfamiliar denied", mode: "risky", foreign: true, deny: true, want: "approve"},
		{name: "failed inspection", mode: "risky", invalid: true, want: "inspect"},
		{name: "one entry", mode: "risky", single: true, want: "inspect approve download"},
		{name: "no picker", mode: "risky", noPicker: true, deny: true, want: "approve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			trace := filepath.Join(bin, "trace")
			t.Setenv("TRACE", trace)
			t.Setenv("PREVIEW", `{"_type":"playlist","entries":[{"title":"One"},{"title":"Two"}]}`)
			if tc.selected != nil {
				t.Setenv("PREVIEW", `{"_type":"playlist","entries":[{},{},{},{},{}]}`)
			}
			if tc.invalid {
				t.Setenv("PREVIEW", "invalid JSON")
			}
			if tc.single {
				t.Setenv("PREVIEW", `{"_type":"playlist","entries":[{"title":"One"}]}`)
			}
			record := func(step string) {
				f, err := os.OpenFile(trace, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if _, err := fmt.Fprintln(f, step); err != nil {
					t.Fatal(err)
				}
			}
			ctx := t.Context()
			if !tc.noPicker {
				ctx = WithPlaylistConfirm(ctx, func(p media.PlaylistPrompt) (media.PlaylistChoice, error) {
					record("picker")
					if tc.selected != nil {
						if !slices.Equal(p.Selected, tc.selected) {
							t.Fatalf("preselected %v, want %v", p.Selected, tc.selected)
						}
						return "[2,5]", nil
					}
					if tc.cancel {
						return media.PlaylistCancel, nil
					}
					return media.PlaylistFirst, nil
				})
			}
			confirm := func(_ context.Context, a Approval) <-chan bool {
				record("approve")
				answer := make(chan bool, 1)
				answer <- !tc.deny
				return answer
			}
			if tc.kind == "" {
				tc.kind = "download_video"
			}
			if tc.options == "" {
				tc.options = `"playlist":true`
			}
			provider := chatFunc(func(_ context.Context, h []Message) (Message, error) {
				if h[len(h)-1].Role == "user" {
					args := json.RawMessage(`{"url":"` + url + `",` + tc.options + "}")
					return Message{Calls: []Call{{"id", tc.kind, args}}}, nil
				}
				return Message{Text: "done"}, nil
			})
			agent := Agent{}
			if !tc.foreign {
				agent.history = []Message{{Role: "user", Text: "show " + url}, {Role: "assistant", Text: "playlist"}}
			}
			tools := testMediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: t.TempDir()})
			request := "download tracks 2 and 1"
			if tc.selected != nil {
				request = "Download the second and fifth tracks from this playlist: " + url
			}
			_, err := agent.Turn(ctx, provider, tools, request, tc.mode, confirm, nil)
			if (tc.cancel && !errors.Is(err, context.Canceled)) || (!tc.cancel && err != nil) {
				t.Fatal(err)
			}
			log, err := os.ReadFile(trace)
			if err != nil || strings.Join(strings.Fields(string(log)), " ") != tc.want {
				t.Fatalf("got %q (%v), want %q", log, err, tc.want)
			}
		})
	}
}

func TestPlaylistVariants(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixture")
	}
	const link = "https://www.youtube.com/playlist?list=PLtracks"
	bin := t.TempDir()
	folder := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
 *' --flat-playlist '*) echo '{"_type":"playlist","entries":[{"id":"one"},{"id":"two"},{"id":"three"},{"id":"four"},{"id":"five"}]}' ;;
 *) echo saved > track.mp4 ;;
esac`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	call := func(id, kind, options string) Call {
		return Call{id, "download_" + kind, json.RawMessage(`{"url":"` + link + `",` + options + `}`)}
	}
	calls := []Call{
		call("a", "video", `"height":720,"playlist_items":[1,2]`),
		call("b", "video", `"height":720,"compatible":false,"playlist_items":[2,1]`),
		call("strict", "video", `"height":720,"container":"mp4","playlist_items":[1,2]`),
		call("exact", "video", `"height":720,"exact_height":true,"playlist_items":[1,2]`),
		call("c", "video", `"height":1080,"playlist_items":[1,2]`),
		call("d", "video", `"height":720,"playlist_items":[2]`),
		call("e", "audio", `"format":"mp3"`),
		call("f", "audio", `"format":"flac"`),
		{"excluded", "download_video", json.RawMessage(`{"url":"https://youtu.be/two","height":480}`)},
	}
	pickers := 0
	ctx := WithPlaylistConfirm(t.Context(), func(p media.PlaylistPrompt) (media.PlaylistChoice, error) {
		pickers++
		return "[1]", nil
	})
	provider := chatFunc(func(_ context.Context, h []Message) (Message, error) {
		if h[len(h)-1].Role != "tool" {
			return Message{Calls: calls}, nil
		}
		for _, m := range h[len(h)-len(calls):] {
			if m.ID == "excluded" {
				if !strings.Contains(m.Text, "permission denied") {
					t.Errorf("excluded entry bypassed approval: %+v", m)
				}
				continue
			}
			if strings.Contains(m.Text, `"skipped":true`) != (m.ID == "b") || strings.Contains(m.Text, `"error"`) {
				t.Errorf("unexpected result: %+v", m)
			}
		}
		return Message{Text: "done"}, nil
	})
	tools := testMediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder})
	if _, err := (&Agent{}).Turn(ctx, provider, tools, "Download variants from "+link, "never", nil, nil); err != nil || pickers != 7 {
		t.Fatalf("pickers=%d err=%v", pickers, err)
	}
}

func TestChangedPlaylistSelectionIsFinal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixture")
	}
	const link = "https://www.youtube.com/playlist?list=PLtracks"
	bin := t.TempDir()
	folder := t.TempDir()
	trace := filepath.Join(bin, "trace")
	t.Setenv("TRACE", trace)
	const script = `#!/bin/sh
echo call >> "$TRACE"
case " $* " in
 *' --flat-playlist '*) echo '{"_type":"playlist","entries":[{"id":"one"},{"id":"two"},{"id":"three"},{"id":"four"},{"id":"five"}]}' ;;
 *' --playlist-items 1,3,4 '*) for n in one three four; do echo saved > "$n.mp4"; done ;;
 *) exit 1 ;;
esac`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	pickers := 0
	ctx := WithPlaylistConfirm(t.Context(), func(p media.PlaylistPrompt) (media.PlaylistChoice, error) {
		pickers++
		if !slices.Equal(p.Selected, []int{2, 5}) {
			t.Fatalf("picker got %v", p.Selected)
		}
		return "[1,3,4]", nil
	})
	tools := testMediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder})
	args := json.RawMessage(`{"url":"` + link + `","playlist_items":[2,5]}`)
	step := 0
	provider := chatFunc(func(_ context.Context, h []Message) (Message, error) {
		step++
		switch step {
		case 1:
			return Message{Calls: []Call{{"original", "download_video", args}}}, nil
		case 2:
			var result struct {
				Confirmed struct {
					Items []int `json:"items"`
				} `json:"confirmed_playlist"`
				Files []string `json:"files"`
			}
			last := h[len(h)-1].Text
			if json.Unmarshal([]byte(last), &result) != nil || !slices.Equal(result.Confirmed.Items, []int{1, 3, 4}) || len(result.Files) != 3 {
				t.Errorf("wrong completion: %s", last)
			}
			return Message{Calls: []Call{{"list", "list_downloads", json.RawMessage(`{}`)}}}, nil
		case 3:
			return Message{Calls: []Call{
				{"saved", "download_video", json.RawMessage(`{"url":"https://www.youtube.com/watch?v=one"}`)},
				{"deselected", "download_video", json.RawMessage(`{"url":"https://youtu.be/two"}`)},
				{"retry", "download_video", args},
			}}, nil
		case 4:
			for _, reply := range h[len(h)-5 : len(h)-2] {
				if reply.ID == "deselected" && (!strings.Contains(reply.Text, `"deselected":true`) || strings.Contains(reply.Text, "already downloaded")) {
					t.Fatalf("incorrect deselection: %s", reply.Text)
				}
				if reply.Role != "tool" || !strings.Contains(reply.Text, `"skipped":true`) {
					t.Fatalf("unhandled duplicate: %+v", reply)
				}
			}
			return Message{Calls: []Call{{"new-request", "download_video", args}}}, nil
		}
		return Message{Text: "done"}, nil
	})
	agent := Agent{}
	approvals := 0
	confirm := func(context.Context, Approval) <-chan bool {
		approvals++
		ch := make(chan bool, 1)
		ch <- false
		return ch
	}
	out, err := agent.Turn(ctx, provider, tools, "Download tracks 2 and 5 from "+link, "risky", confirm, nil)
	log, readErr := os.ReadFile(trace)
	if err != nil || out.StoppedBecause != "done" || step != 3 || !strings.Contains(out.Text, "1, 3, 4") || readErr != nil || string(log) != "call\ncall\n" || approvals != 0 || pickers != 1 {
		t.Fatalf("out=%+v err=%v trace=%q approvals=%d pickers=%d", out, err, log, approvals, pickers)
	}

	// A new user request for the same playlist must still open the picker.
	ctx = WithPlaylistConfirm(t.Context(), func(media.PlaylistPrompt) (media.PlaylistChoice, error) {
		pickers++
		return media.PlaylistCancel, nil
	})
	_, err = agent.Turn(ctx, provider, tools, "Now download tracks 2 and 5", "risky", confirm, nil)
	if !errors.Is(err, context.Canceled) || pickers != 2 || approvals != 0 {
		t.Fatal(err, pickers, approvals)
	}
}

func TestPlaylistCompletionAtStepLimit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		downloadStep int
		failRead     bool
		want         string
	}{
		{"download on last step", 8, false, "done"},
		{"repeated folder checks", 1, false, "done"},
		{"failed follow-up", 1, true, "max_steps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := 0
			provider := chatFunc(func(context.Context, []Message) (Message, error) {
				step++
				name := "list_downloads"
				args := json.RawMessage(`{}`)
				if step == tc.downloadStep {
					name = "download_video"
					args = json.RawMessage(`{"url":"https://example.test/album","playlist_items":[2,5]}`)
				}
				return Message{Calls: []Call{{fmt.Sprint(step), name, args}}}, nil
			})
			tools := []Tool{
				{Declaration: Declaration{Name: "download_video"}, Prepare: func(json.RawMessage) (Action, error) {
					return Action{Run: func(context.Context) (any, error) {
						return media.DownloadResult{Files: []string{"three.mp4", "four.mp4"}, ConfirmedPlaylist: &media.ConfirmedPlaylist{Items: []int{3, 4}}}, nil
					}}, nil
				}},
				{Declaration: Declaration{Name: "list_downloads"}, Prepare: func(json.RawMessage) (Action, error) {
					return Action{Run: func(context.Context) (any, error) {
						if tc.failRead {
							return nil, errors.New("folder unavailable")
						}
						return []string{"three.mp4", "four.mp4"}, nil
					}}, nil
				}},
			}
			var displayed string
			ctx := WithEvents(t.Context(), func(e fields) {
				if e["type"] == "assistant_text" {
					displayed = e["text"].(string)
				}
			})
			agent := Agent{}
			result, err := agent.Turn(ctx, provider, tools, "Download tracks 2 and 5", "never", nil, nil)
			if err != nil || result.Steps != 8 || result.StoppedBecause != tc.want || displayed != result.Text || agent.history[len(agent.history)-1].Text != result.Text {
				t.Fatalf("result=%+v displayed=%q err=%v", result, displayed, err)
			}
			if tc.want == "done" && (!strings.Contains(result.Text, "tracks 3, 4") || strings.Contains(result.Text, "stopped")) {
				t.Fatal(result.Text)
			}
		})
	}
}
