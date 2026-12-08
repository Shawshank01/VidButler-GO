package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDownloadValidation(t *testing.T) {
	c := Context{}
	u := "https://example.test/video"
	for _, o := range []DownloadOptions{{URL: "file:///etc/hosts"}, {URL: u, FormatCode: "--exec"}, {URL: u, Container: "../file"}, {URL: u, MaxHeight: -1}, {URL: u, Compatible: true, Container: "mkv"}} {
		if _, e := o.flags("download_video", c); e == nil {
			t.Fatal(o)
		}
	}
	if _, e := (DownloadOptions{URL: u, Lang: "en,all"}).flags("download_subtitles", c); e == nil {
		t.Fatal("language accepted")
	}
	if _, e := (DownloadOptions{URL: u, Height: 1440, FormatCode: "313+140"}).flags("download_video", c); !errors.Is(e, ErrFormatResolutionConflict) {
		t.Fatal(e)
	}
	clip := DownloadOptions{URL: u, Start: "0:02.500", End: "0:04.25", MediaType: "video"}
	args, e := clip.flags("download_section", c)
	if e != nil || !slices.Contains(args, "*2.5-4.25") || args[len(args)-2] != "--" {
		t.Fatal(args, e)
	}
	if _, e = clip.flags("download_section", Context{Proxy: "socks5://localhost:1234"}); e == nil {
		t.Fatal("SOCKS clip accepted")
	}
	clip.End = "0:02"
	if _, e = clip.flags("download_section", c); e == nil {
		t.Fatal("reversed range accepted")
	}
}

func TestInvalidLanguageIsRejectedBeforeLookingUpSubtitles(t *testing.T) {
	r := Runner{ToolsDir: "relative-tools-dir"}
	c := Context{}
	const link, lang = "https://example.test/video", "en,all"
	_, download := r.Fetch(t.Context(), c, "download_subtitles", DownloadOptions{URL: link, Lang: lang})
	_, hardsub := r.HardsubResult(t.Context(), c, link, lang, "", "")
	_, transcript := r.TimedTranscript(t.Context(), c, link, lang)
	for _, err := range []error{download, hardsub, transcript} {
		var validation ValidationError
		if !errors.As(err, &validation) || err != ValidateLang(lang) {
			t.Errorf("expected a language validation error, got %v", err)
		}
	}
}

func TestDownloadStageReusesOnlyMatchingFiles(t *testing.T) {
	folder := t.TempDir()
	r := new(Runner)
	var reused []string
	stage := func(contents string) error {
		_, err := r.stageDownload(t.Context(), Context{Folder: folder}, func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte(contents), 0600)
		}, nil, nil, &reused)
		return err
	}
	if err := stage("first"); err != nil || len(reused) != 0 {
		t.Fatal(reused, err)
	}
	if err := stage("first"); err != nil || !slices.Equal(reused, []string{"clip.mp4"}) {
		t.Fatal(reused, err)
	}
	if err := stage("other"); !errors.Is(err, errOutputConflict) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "clip.mp4")); err != nil || string(data) != "first" {
		t.Fatal(string(data), err)
	}
}
func TestCancelledStage(t *testing.T) {
	folder := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, e := new(Runner).stage(ctx, Context{Folder: folder}, func(dir string) error { cancel(); return os.WriteFile(filepath.Join(dir, "fixture"), nil, 0600) })
	files, _ := os.ReadDir(folder)
	if e == nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}
func TestCaptionsAndProgress(t *testing.T) {
	s := captionText("WEBVTT\n\n00:00.000 --> 00:01.000\n<b>hello</b> &amp; goodbye\n")
	if s != "[00:00.000] hello & goodbye\n" {
		t.Fatal(s)
	}
	var pct []string
	w := progressWriter{emit: func(v string) { pct = append(pct, v) }}
	w.Write([]byte("private diagnostic\nvidbutler-pro"))
	w.Write([]byte("gress: 34.2%\n"))
	if len(pct) != 1 || pct[0] != "[download] 34.2%" {
		t.Fatal(pct)
	}
}

func TestCaptionPagesPreserveCuesAndSplitOnlyOversizedCues(t *testing.T) {
	transcript := parseCaptionTranscript("WEBVTT\n\n00:01.000 --> 00:01.900\none\n\n00:02.000 --> 00:02.900\nsecond cue\n\n00:03.000 --> 00:03.900\nHi\n", false)
	pages := transcript.Pages(39)
	want := []CaptionPage{
		{From: "00:01.000", Through: "00:02.900", Text: "[00:01.000] one\n[00:02.000] second cue\n"},
		{From: "00:03.000", Through: "00:03.900", Text: "[00:03.000] Hi\n", cue: 2},
	}
	if !slices.Equal(pages, want) {
		t.Fatal(pages)
	}
	transcript = parseCaptionTranscript("WEBVTT\n\n00:04.000 --> 00:05.000\n🙂🙂🙂🙂🙂🙂🙂🙂 café\n", false)
	want = []CaptionPage{
		{From: "00:04.000", Through: "00:05.000", Text: "[00:04.000] 🙂🙂🙂🙂🙂🙂🙂\n"},
		{From: "00:04.000", Through: "00:05.000", Text: "[00:04.000] 🙂 café\n", offset: 7},
	}
	if pages := transcript.Pages(20); !slices.Equal(pages, want) {
		t.Fatal(pages)
	}
	if pages := transcript.PagesFrom(want[1], 40); !slices.Equal(pages, want[1:]) {
		t.Fatal(pages)
	}
}

func TestRollingCaptionsDeduplicateOnlyAdjacentCues(t *testing.T) {
	const input = "WEBVTT\r\n\r\nSTYLE\r\n00:00.000 --> 00:01.000\r\nmetadata\r\n\r\n" +
		"REGION\r\n00:00.000 --> 00:01.000\r\nmetadata\r\n\r\n" +
		"00:01.000 --> 00:02.000\r\nfirst\r\nsecond\r\n\r\n" +
		"00:02.000 --> 00:03.000\r\nfirst\r\nsecond\r\n \t\r\n" +
		"00:03.000 --> 00:04.000\r\nsecond\r\nthird\r\n\r\n" +
		"00:09.000 --> 00:10.000\r\nsecond\r\nthird\r\n"
	if got := string(parseCaptionTranscript(input, true).Text); got != "[00:01.000] first second\n[00:03.000] third\n[00:09.000] second third\n" {
		t.Fatal(got)
	}
	if got := string(parseCaptionTranscript(input, false).Text); got != "[00:01.000] first second\n[00:02.000] first second\n[00:03.000] second third\n[00:09.000] second third\n" {
		t.Fatal(got)
	}
}
