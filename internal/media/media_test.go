package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPathsAndCleanup(t *testing.T) {
	folder := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep")
	os.WriteFile(outside, []byte("original"), 0600)
	if e := os.Symlink(outside, filepath.Join(folder, "link")); e == nil {
		if Delete(folder, []string{"link"}) == nil {
			t.Fatal("accepted symlink")
		}
	}
	for _, n := range []string{"../keep", "..", "a/b", "a\\b", "a:b"} {
		if Delete(folder, []string{n}) == nil {
			t.Fatal(n)
		}
	}
	r := Runner{}
	_, e := r.withOutput(t.Context(), Context{Folder: folder}, func(dir string) error {
		os.WriteFile(filepath.Join(dir, "partial"), nil, 0600)
		return errors.New("failed")
	})
	if e == nil {
		t.Fatal("expected failure")
	}
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatal("leaked scratch directory")
		}
	}
}
func TestMediaRoundTrip(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("requires ffmpeg")
	}
	folder := t.TempDir()
	src := filepath.Join(t.TempDir(), "tone.wav")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.2", src).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	data, _ := os.ReadFile(src)
	os.WriteFile(filepath.Join(folder, "tone.wav"), data, 0600)
	var progress []string
	r := Runner{OnProgress: func(line string) { progress = append(progress, line) }}
	c := Context{Folder: folder}
	name, e := r.Audio(t.Context(), c, "tone.wav", "mp3")
	if e != nil || name != "tone.mp3" {
		t.Fatal(name, e)
	}
	if len(progress) == 0 || !strings.HasPrefix(progress[len(progress)-1], "[ffmpeg] 100.0%") {
		t.Fatal(progress)
	}
	name, e = r.Audio(t.Context(), c, "TONE", "mp3")
	if e != nil || name != "tone_audio.mp3" {
		t.Fatal(name, e)
	}
	if _, e := r.Audio(t.Context(), c, "tone.wav", "mp3"); !errors.Is(e, errOutputConflict) {
		t.Fatal("expected occupied output names to be protected", e)
	}
	if _, e := exec.LookPath("yt-dlp"); e != nil {
		t.Skip("requires yt-dlp")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		w.Write(data)
	}))
	defer server.Close()
	if _, e = r.Info(t.Context(), c, server.URL+"/fixture.wav"); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Fetch(t.Context(), c, "download_video", DownloadOptions{URL: server.URL + "/fixture.wav", Container: "mkv"}); e != nil {
		t.Fatal(e)
	}
}
func TestCancelTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process fixture")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "survived")
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `(sleep 0.6; touch "$1") & touch "$2"; wait`, "test", marker, ready)
	contain(cmd)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 200; i++ {
		if _, e := os.Stat(ready); e == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, e := os.Stat(ready); e != nil {
		t.Fatal(e)
	}
	cancel()
	if cmd.Wait() == nil {
		t.Fatal("expected cancellation")
	}
	time.Sleep(700 * time.Millisecond)
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("descendant survived")
	}
}

func TestProxyBypassOnlyClearedForHTTP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "yt-dlp")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf '%s|%s' \"$NO_PROXY\" \"$no_proxy\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NO_PROXY", "upper.test")
	t.Setenv("no_proxy", "lower.test")
	r := Runner{ToolsDir: dir}
	for _, tc := range []struct{ proxy, want string }{
		{"http://proxy.test:8080/", "|"},
		{"socks5://proxy.test:1080/", "upper.test|lower.test"},
	} {
		got, err := r.run(t.Context(), "yt-dlp", dir, []string{"--proxy", tc.proxy, "--", "https://example.test"})
		if err != nil || string(got) != tc.want {
			t.Fatal(string(got), err)
		}
	}
}
