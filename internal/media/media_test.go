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
	_, e := r.stageOutputs(t.Context(), Context{Folder: folder}, func(dir string) error {
		os.WriteFile(filepath.Join(dir, "partial"), nil, 0600)
		return errors.New("failed")
	}, nil, nil)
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
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.2", "-c:a", "pcm_s24le", src).CombinedOutput(); e != nil {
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
	name, e = r.Audio(t.Context(), c, "tone.wav", "wav")
	if e != nil || name != "tone_audio.wav" {
		t.Fatal(name, e)
	}
	codec, e := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=codec_name", "-of", "csv=p=0", filepath.Join(folder, name)).CombinedOutput()
	if e != nil || strings.TrimSpace(string(codec)) != "pcm_s16le" {
		t.Fatalf("expected 16-bit PCM WAV, got %q: %v", codec, e)
	}
	if _, e := exec.LookPath("yt-dlp"); e != nil {
		t.Skip("requires yt-dlp")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/playlist.html" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<title>Demo | playlist</title><audio src="/one.wav"></audio><audio src="/two.wav"></audio><audio src="/three.wav"></audio>`))
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Write(data)
	}))
	defer server.Close()
	if _, e = r.Info(t.Context(), c, server.URL+"/fixture.wav"); e != nil {
		t.Fatal(e)
	}
	if _, e = r.fetch(t.Context(), c, "download_video", DownloadOptions{URL: server.URL + "/fixture.wav", Container: "mkv"}, nil); e != nil {
		t.Fatal(e)
	}
	progress = nil
	result, e := r.DownloadConfirm(t.Context(), c, "download_audio", DownloadOptions{URL: server.URL + "/playlist.html", Format: "mp3", PlaylistItems: []int{1, 3}}, func(p PlaylistPrompt) (PlaylistChoice, error) {
		if len(p.Entries) != 3 || len(p.Selected) != 2 || p.Selected[1] != 3 {
			t.Fatalf("unexpected preview: %+v", p)
		}
		return "[1,3]", nil
	})
	if e == nil && (result.ConfirmedPlaylist == nil || len(result.Files) != 2) {
		t.Fatalf("unexpected result: %+v", result)
	}
	if e != nil {
		t.Fatal(e)
	}
	log := strings.Join(progress, "\n")
	for _, want := range []string{`"current":1,"total":2,"index":1`, `"current":2,"total":2,"index":3`, "Demo | playlist", "[converting]", `"downloaded":`} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %s in %s", want, log)
			break
		}
	}
}

func TestAudioEncodingArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	for tool, script := range map[string]string{
		"ffprobe": `printf '{"streams":[{"codec_name":"%s"}]}\n' "$VIDBUTLER_TEST_AUDIO_CODEC"`,
		"ffmpeg": `for output do :; done
printf '%s\n' "$@" > "$output"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := Runner{ToolsDir: tools}
	for _, tc := range []struct {
		format, source string
		want           []string
	}{
		{"mp3", "aac", []string{"libmp3lame", "-q:a", "2"}},
		{"m4a", "alac", []string{"aac", "-b:a", "192k"}},
		{"opus", "aac", []string{"libopus", "-b:a", "160k"}},
		{"wav", "pcm_s24le", []string{"pcm_s16le"}},
		{"mp3", "mp3", []string{"copy"}},
		{"m4a", "aac", []string{"copy"}},
		{"opus", "opus", []string{"copy"}},
		{"best", "pcm_s24le", []string{"copy"}},
	} {
		t.Run(tc.format+"/"+tc.source, func(t *testing.T) {
			t.Setenv("VIDBUTLER_TEST_AUDIO_CODEC", tc.source)
			folder := t.TempDir()
			if err := os.WriteFile(filepath.Join(folder, "clip.mkv"), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := r.Audio(t.Context(), Context{Folder: folder}, "clip.mkv", tc.format)
			if err != nil {
				t.Fatal(err)
			}
			args, err := os.ReadFile(filepath.Join(folder, file))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(args), "\n-c:a\n"+strings.Join(tc.want, "\n")+"\n-n\n") {
				t.Fatalf("want audio options %v, got %q", tc.want, args)
			}
		})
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

func TestToolScratchIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	hostTemp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, hostTemp)
	}
	r := Runner{ToolsDir: t.TempDir(), CacheDir: t.TempDir()}
	const script = `#!/bin/sh
test "$TMPDIR" = "$TMP" && test "$TMPDIR" = "$TEMP" || exit 1
touch "$TMPDIR/fixture" || exit 1
printf '%s' "$TMPDIR"
exit "$1"
`
	for _, tool := range []string{"ffprobe", "ffmpeg"} {
		if err := os.WriteFile(filepath.Join(r.ToolsDir, tool), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var previous string
	for _, tc := range []struct{ tool, status string }{{"ffprobe", "0"}, {"ffmpeg", "1"}} {
		out, err := r.runTool(t.Context(), tc.tool, "", []string{tc.status})
		if (err == nil) != (tc.status == "0") {
			t.Fatal(tc.tool, err)
		}
		scratch := string(out.stdout)
		if filepath.Dir(scratch) != filepath.Join(r.CacheDir, "scratch") || scratch == previous {
			t.Fatalf("expected a private scratch directory for %s, got %q", tc.tool, scratch)
		}
		if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected scratch cleanup for %s, got %v", tc.tool, err)
		}
		previous = scratch
	}
}
