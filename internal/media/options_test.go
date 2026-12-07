package media

import (
	"context"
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
