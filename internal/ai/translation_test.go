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
		if _, ok := parseTranslations(bad, 2, 0); ok {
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
			req.Cues[i].Text += "訳"
		}
		data, _ := json.Marshal(req.Cues)
		return Message{Text: string(data)}, nil
	}
	got, err := translateLines(t.Context(), write, []string{"日本語", "中文", "한국어", "Français"}, "en", "ja", 3000)
	if err != nil || calls != 4 || !slices.Equal(got, []string{"日本語訳", "中文訳", "한국어訳", "Français訳"}) {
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

func TestSubtitleStyle(t *testing.T) {
	lines := []string{"やっちまった", "アイドルの小笠原ちゃん", "女優の相田瑛美ちゃん"}
	write := func(_ context.Context, system, _ string) (Message, error) {
		if !strings.Contains(system, "酱") || !strings.Contains(system, "punctuation") {
			t.Fatal(system)
		}
		return Message{Text: `[{"id":1,"text":"我搞砸了。"},{"id":2,"text":"偶像小笠原酱。"},{"id":3,"text":"女演员相田瑛美ちゃん"}]`}, nil
	}
	got, err := translateLines(t.Context(), write, lines, "ja-orig", "zh-Hans", 3000)
	if err != nil || !slices.Equal(got, []string{"我搞砸了", "偶像小笠原酱", "女演员相田瑛美酱"}) {
		t.Fatal(got, err)
	}

	for _, tc := range []struct{ source, target, original, translated, want string }{
		{"ja", "zh-TW", "小笠原ちゃん！", "小笠原酱！", "小笠原醬！"},
		{"ja", "zh", "相田ちゃん", "相田ちゃん。", "相田酱"},
		{"ja", "zh", "ちゃんと", "ちゃんと", "ちゃんと"},
		{"ja", "en", "小笠原ちゃん", "Ogasawara-chan.", "Ogasawara-chan"},
		{"ja", "zh", "やっちまった。", "我搞砸了。", "我搞砸了。"},
		{"fr", "en", "Ça va ?", "Are you OK?", "Are you OK?"},
		{"en", "fr", "Go now", "Pars maintenant !", "Pars maintenant"},
		{"en", "ja", "♪ I see ♪", "♪ 分かった。 ♪", "♪ 分かった ♪"},
		{"ja", "en", "「本当？」", "“Really?”", "“Really?”"},
		{"fr", "en", "aux États-Unis", "in the U.S.", "in the U.S."},
		{"en", "zh", "Wait…", "等一下……", "等一下……"},
		{"en", "zh", "What", "？", "？"},
	} {
		if got := cleanSubtitle(tc.original, tc.translated, chanTranslation(tc.source, tc.target)); got != tc.want {
			t.Errorf("%s -> %q, want %q", tc.original, got, tc.want)
		}
	}
}

func TestSubtitleGlossaryAcrossBatches(t *testing.T) {
	lines := make([]string, 61)
	for i := range lines {
		lines[i] = "Bonjour"
	}
	lines[0] = "Bonjour Lumière"
	lines[60] = "Au revoir Lumière"
	calls := 0
	write := func(_ context.Context, _, data string) (Message, error) {
		calls++
		var req struct {
			Cues     []translationCue
			Glossary []subtitleTerm
		}
		if err := json.Unmarshal([]byte(data), &req); err != nil {
			t.Fatal(err)
		}
		if calls == 2 && !slices.Equal(req.Glossary, []subtitleTerm{{"Lumière", "光"}}) {
			t.Fatal(req.Glossary)
		}
		var reply []translatedCue
		for _, cue := range req.Cues {
			item := translatedCue{translationCue: translationCue{ID: cue.ID, Text: "你好"}}
			if cue.ID == 1 {
				item.Text = "你好光。"
				item.Terms = []subtitleTerm{{"Lumière", "光"}, {"Lumière", "虚构"}, {"Absent", "你好"}, {"Bonjour", "你好"}}
			}
			if cue.ID == 61 {
				item.Text = "再见光"
			}
			reply = append(reply, item)
		}
		b, _ := json.Marshal(reply)
		return Message{Text: string(b)}, nil
	}
	got, err := translateLines(t.Context(), write, lines, "fr", "zh", 12000)
	if err != nil || calls != 2 || got[0] != "你好光" || got[60] != "再见光" {
		t.Fatal(got, calls, err)
	}
}
