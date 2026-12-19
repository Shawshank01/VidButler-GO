package media

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestClipVideoBitrateSizing(t *testing.T) {
	for _, tc := range []struct {
		name            string
		requestedHeight int
		probed          *clipStreamInfo
		want            string
	}{
		{"uncapped fallback", 0, nil, "12000k"},
		{"requested height fallback", 1080, nil, "8000k"},
		{"above 4320p uses highest tier", 0, &clipStreamInfo{Width: 10240, Height: 5760}, "40000k"},
		{"above 4320p caps source bitrate", 0, &clipStreamInfo{Width: 10240, Height: 5760, VBR: 35000}, "40000k"},
		{"portrait shorter edge", 0, &clipStreamInfo{Width: 1080, Height: 1920}, "8000k"},
		{"capped at tier ceiling", 0, &clipStreamInfo{Width: 1920, Height: 1080, VBR: 9500, VCodec: "avc1"}, "8000k"},
		{"floored at minimum", 0, &clipStreamInfo{Width: 1920, Height: 1080, VBR: 200, VCodec: "avc1"}, "500k"},
		{"h264 headroom", 0, &clipStreamInfo{Width: 1920, Height: 1080, VBR: 1200, VCodec: "avc1.4d401f"}, "1500k"},
		{"vp9 headroom", 0, &clipStreamInfo{Width: 1920, Height: 1080, VBR: 1200, VCodec: "vp09.00.40.08"}, "1800k"},
		{"av1 headroom", 0, &clipStreamInfo{Width: 1280, Height: 720, VBR: 1500, VCodec: "av01.0.04M.08"}, "2250k"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clipVideoBitrate(tc.requestedHeight, tc.probed); got != tc.want {
				t.Fatalf("clipVideoBitrate(%d, %+v) = %q, want %q", tc.requestedHeight, tc.probed, got, tc.want)
			}
		})
	}
}

func TestExtractClipStreamInfo(t *testing.T) {
	if got := extractClipStreamInfo([]byte(`{"width":1920,"height":1080,"requested_formats":[{"width":1920,"height":1080,"vbr":1400,"vcodec":"avc1.640028","acodec":"none"},{"abr":128,"vcodec":"none","acodec":"mp4a.40.2"}]}`)); got == nil || got.Width != 1920 || got.Height != 1080 || got.VBR != 1400 || got.VCodec != "avc1.640028" {
		t.Fatalf("merged requested_formats: %+v", got)
	}
	if got := extractClipStreamInfo([]byte(`{"requested_formats":[{"width":1280,"height":720,"tbr":2200,"vcodec":"vp9","acodec":"none"},{"abr":128,"vcodec":"none","acodec":"opus"}]}`)); got == nil || got.Width != 1280 || got.Height != 720 || got.VBR != 2200 || got.VCodec != "vp9" {
		t.Fatalf("video-only tbr fallback: %+v", got)
	}
	if got := extractClipStreamInfo([]byte(`{"width":1280,"height":720,"tbr":1000,"abr":128,"vcodec":"avc1","acodec":"mp4a.40.2"}`)); got == nil || got.VBR != 872 {
		t.Fatalf("muxed tbr estimate: %+v", got)
	}
	if got := extractClipStreamInfo([]byte(`{"vcodec":"none","acodec":"opus"}`)); got != nil {
		t.Fatalf("audio-only should return nil: %+v", got)
	}
	if got := extractClipStreamInfo([]byte(`not json`)); got != nil {
		t.Fatalf("invalid json should return nil: %+v", got)
	}
}

func TestClipPreFlightProbeAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	toolsDir := t.TempDir()
	logFile := filepath.Join(toolsDir, "yt-dlp.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + logFile + `
for arg in "$@"; do
  if [ "$arg" = "-j" ]; then
    case "$*" in
      *probe-fail*) exit 1 ;;
      *probe-cancel*) sleep 2; exit 0 ;;
    esac
    printf '[youtube] Extracting URL\n'
    printf '{"requested_formats":[{"width":1920,"height":1080,"vbr":1200,"vcodec":"avc1.4d401f","acodec":"none"}]}\n'
    exit 0
  fi
done
case "$*" in
  *encoder-fallback*)
    case "$*" in
      *h264_videotoolbox*) printf '[h264_videotoolbox @ 0x1] Could not initialize encoder\n' >&2; exit 1 ;;
      *aac_at*) printf 'Unknown encoder aac_at\n' >&2; exit 1 ;;
    esac ;;
esac
printf 'clip fixture\n' > clip.out
`
	if err := os.WriteFile(filepath.Join(toolsDir, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	r := Runner{ToolsDir: toolsDir}

	t.Run("uncapped MP4 uses probed bitrate", func(t *testing.T) {
		os.Remove(logFile)
		folder := t.TempDir()
		files, err := r.fetch(t.Context(), Context{Folder: folder}, "download_section", DownloadOptions{
			URL: "https://example.test/ok", MediaType: "video", Start: "10", End: "20",
		}, nil)
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		logged, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], "--skip-download -j") || !strings.Contains(lines[1], "-b:v 1500k") {
			t.Fatalf("unexpected invocations:\n%s", logged)
		}
	})

	t.Run("probe failure falls back to 12000k", func(t *testing.T) {
		os.Remove(logFile)
		folder := t.TempDir()
		files, err := r.fetch(t.Context(), Context{Folder: folder}, "download_section", DownloadOptions{
			URL: "https://example.test/probe-fail", MediaType: "video", Start: "10", End: "20",
		}, nil)
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		logged, _ := os.ReadFile(logFile)
		lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], "-b:v 12000k") {
			t.Fatalf("expected 12000k fallback:\n%s", logged)
		}
	})

	t.Run("macOS encoder fallback keeps MP4 remux and reports both retries", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("exercises macOS clip encoders")
		}
		os.Remove(logFile)
		var progress []string
		r.OnProgress = func(line string) { progress = append(progress, line) }
		defer func() { r.OnProgress = nil }()
		files, err := r.fetch(t.Context(), Context{Folder: t.TempDir()}, "download_section", DownloadOptions{
			URL: "https://example.test/encoder-fallback", MediaType: "video", Height: 720, Start: "10", End: "20",
		}, nil)
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		logged, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
		if len(lines) != 4 || !strings.Contains(lines[1], "-c:v h264_videotoolbox") ||
			strings.Contains(lines[2], "-c:v ") || strings.Contains(lines[3], "-c:v ") ||
			!strings.Contains(lines[2], "-c:a aac_at") || !strings.Contains(lines[3], "-c:a aac ") ||
			!strings.Contains(lines[3], "--remux-video mp4 -- ") {
			t.Fatal(string(logged))
		}
		if len(progress) != 2 || !strings.Contains(progress[0], "FFmpeg’s default encoder") ||
			!strings.Contains(progress[1], "native AAC encoder") {
			t.Fatal(progress)
		}
	})

	t.Run("non-MP4 and audio skip probe", func(t *testing.T) {
		os.Remove(logFile)
		for _, opt := range []DownloadOptions{
			{URL: "https://example.test/mkv", MediaType: "video", Container: "mkv", Start: "10", End: "20"},
			{URL: "https://example.test/audio", MediaType: "audio", Format: "m4a", Start: "10", End: "20"},
		} {
			if _, err := r.fetch(t.Context(), Context{Folder: t.TempDir()}, "download_section", opt, nil); err != nil {
				t.Fatal(opt, err)
			}
		}
		logged, _ := os.ReadFile(logFile)
		if strings.Contains(string(logged), "-j") {
			t.Fatalf("non-MP4/audio should skip probe:\n%s", logged)
		}
	})

	t.Run("cancelled probe aborts before download", func(t *testing.T) {
		os.Remove(logFile)
		folder := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for range 100 {
				if data, err := os.ReadFile(logFile); err == nil && len(data) > 0 {
					cancel()
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			cancel()
		}()
		_, err := r.fetch(ctx, Context{Folder: folder}, "download_section", DownloadOptions{
			URL: "https://example.test/probe-cancel", MediaType: "video", Start: "10", End: "20",
		}, nil)
		if err == nil {
			t.Fatal("expected cancellation")
		}
		logged, _ := os.ReadFile(logFile)
		if strings.Contains(string(logged), "--download-sections") {
			t.Fatalf("download ran after probe cancel:\n%s", logged)
		}
	})
}
