package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

func TestTranslateLines(t *testing.T) {
	for _, bad := range []string{"", "[]", `[{"id":1,"text":"a"},{"id":1,"text":"b"}]`, `[{"id":1,"text":" "},{"id":2,"text":"b"}]`, `[{"id":1,"text":"a"},{"id":3,"text":"b"}]`} {
		if acceptTranslations(bad, make([]string, 2), 0) {
			t.Fatal(bad)
		}
	}
	calls := 0
	write := func(_ context.Context, system, input string) (Message, error) {
		calls++
		var req struct{ Cues []translationCue }
		if err := json.Unmarshal([]byte(input), &req); err != nil {
			t.Fatal(err)
		}
		if len(req.Cues) > 2 {
			return Message{Text: "invalid"}, nil
		}
		slices.Reverse(req.Cues)
		for i := range req.Cues {
			req.Cues[i].Text += "!"
		}
		data, _ := json.Marshal(req.Cues)
		return Message{Text: string(data)}, nil
	}
	got, err := translateLines(t.Context(), write, []string{"日本語", "中文", "한국어", "Français"}, "en", "ja", 3000)
	if err != nil || calls != 4 || !slices.Equal(got, []string{"日本語!", "中文!", "한국어!", "Français!"}) {
		t.Fatal(got, err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = translateLines(ctx, write, []string{"a"}, "en", "ja", 3000); !errors.Is(err, context.Canceled) || calls != 4 {
		t.Fatal(err, calls)
	}
}

func TestTranslationApprovalAndExport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixture")
	}
	bin := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
 *' --dump-json '*) echo '{"title":"Talk","duration":5,"language":"en","subtitles":{"fr":[{}]},"automatic_captions":{"en-orig":[{}]}}'; exit ;;
esac
cat > caption.en-orig.vtt <<'END'
WEBVTT

00:01.123 --> 00:02.456
Hello

00:02.456 --> 00:04.000
Hello
world
END
`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{false, true} {
		folder := t.TempDir()
		confirmed, called := false, false
		write := func(_ context.Context, system, request string) (Message, error) {
			if !confirmed || !allow || !strings.Contains(request, `"text":"world"`) {
				t.Fatal(request)
			}
			called = true
			return Message{Text: `[{"id":2,"text":"世界"},{"id":1,"text":"こんにちは"}]`}, nil
		}
		tools := mediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder}, write, nil, 3000, "")
		provider := chatFunc(func(_ context.Context, h []Message) (Message, error) {
			if h[len(h)-1].Role == "tool" {
				return Message{Text: h[len(h)-1].Text}, nil
			}
			return Message{Calls: []Call{{"id", "translate_subtitles", json.RawMessage(`{"target_lang":"ja","url":"https://example.test/video"}`)}}}, nil
		})
		confirm := func(_ context.Context, a Approval) <-chan bool {
			if confirmed || !strings.Contains(string(a.Args), `"cue_count":2`) || !strings.Contains(string(a.Args), "en-orig") || strings.Contains(string(a.Args), "Hello") {
				t.Fatal(string(a.Args))
			}
			confirmed = true
			ch := make(chan bool, 1)
			ch <- allow
			return ch
		}
		result, err := new(Agent).Turn(t.Context(), provider, tools, "translate https://example.test/video", "never", confirm, nil)
		if err != nil || !confirmed || called != allow {
			t.Fatal(err, result, called, confirmed)
		}
		entries, err := os.ReadDir(folder)
		if err != nil || (!allow && len(entries) != 0) {
			t.Fatal(entries, err)
		}
		if allow {
			data, err := os.ReadFile(filepath.Join(folder, "Talk.ja.srt"))
			if err != nil || string(data) != "1\n00:00:01,123 --> 00:00:02,456\nこんにちは\n\n2\n00:00:02,456 --> 00:00:04,000\n世界\n\n" {
				t.Fatal(result, string(data), err)
			}
		}
	}
}

func TestTranslationBatchContinuityAndFailures(t *testing.T) {
	lines := make([]string, 121)
	for i := range lines {
		lines[i] = "Hi"
	}
	calls := 0
	write := func(_ context.Context, _, input string) (Message, error) {
		var req struct {
			Cues     []translationCue
			Previous string `json:"previous_translation"`
			Next     string `json:"next_line"`
		}
		if err := json.Unmarshal([]byte(input), &req); err != nil {
			t.Fatal(err)
		}
		if calls > 0 && req.Previous != "Salut" || calls < 2 && req.Next != "Hi" {
			t.Fatal(calls, req)
		}
		calls++
		for i := range req.Cues {
			req.Cues[i].Text = "Salut"
		}
		data, _ := json.Marshal(req.Cues)
		return Message{Text: string(data)}, nil
	}
	out, err := translateLines(t.Context(), write, lines, "en", "fr", 12000)
	if err != nil || len(out) != 121 || calls != 3 || out[120] != "Salut" {
		t.Fatal(err, calls, out)
	}
	for _, stop := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		calls = 0
		broken := func(_ context.Context, _, _ string) (Message, error) {
			calls++
			if stop {
				cancel()
			}
			return Message{Text: "[]"}, nil
		}
		out, err = translateLines(ctx, broken, lines[:1], "en", "fr", 3000)
		cancel()
		if err == nil || out != nil || stop && (!errors.Is(err, context.Canceled) || calls != 1) || !stop && calls != 2 {
			t.Fatal(stop, err, out, calls)
		}
	}
}

func TestTranslationClipTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	bin, folder := t.TempDir(), t.TempDir()
	const script = `#!/bin/sh
case " $* " in
 *' --dump-json '*) echo '{"title":"Talk","duration":80,"language":"fr","subtitles":{"fr":[{}]}}'; exit ;;
esac
cat > caption.fr.vtt <<'END'
WEBVTT

01:07.500 --> 01:09.000
Bonjour

01:09.000 --> 01:11.000
Outside
END
`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(_ context.Context, _, data string) (Message, error) {
		if strings.Contains(data, "Outside") || !strings.Contains(data, "Bonjour") {
			t.Fatal(data)
		}
		return Message{Text: `[{"id":1,"text":"Hello"}]`}, nil
	}
	for _, tool := range mediaTools(&media.Runner{ToolsDir: bin}, media.Context{Folder: folder}, write, nil, 3000, "") {
		if tool.Name != "translate_subtitles" && tool.Name != "download_with_translated_hardsub" {
			continue
		}
		args, _ := normalizeArgs(tool, json.RawMessage(`{"url":"https://example.test/video","end_time":"1:08.2","target_lang":"en","keep_original_subtitles":true}`), []Message{{Role: "user", Text: "burn them into the top of the video"}})
		action, err := tool.Prepare(args)
		if err != nil {
			t.Fatal(tool.Name, err)
		}
		if tool.Name == "download_with_translated_hardsub" {
			if !strings.Contains(string(args), `"position":"top"`) {
				t.Fatal(string(args))
			}
			continue
		}
		preview, err := action.translationPreview(t.Context())
		if err != nil || preview["cue_count"] != 1 || preview["start_time"] != "0" || preview["end_time"] != "1:08.2" {
			t.Fatal(preview, err)
		}
		if _, err := action.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"Talk [clip 0-68.2].en.srt": "00:01:07,500 --> 00:01:08,200\nHello", "Talk [clip 0-68.2].fr.vtt": "00:01:07.500 --> 00:01:08.200\nBonjour"} {
			data, err := os.ReadFile(filepath.Join(folder, name))
			if err != nil || !strings.Contains(string(data), want) || strings.Contains(string(data), "Outside") {
				t.Fatal(name, string(data), err)
			}
		}
	}
}
