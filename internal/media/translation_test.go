package media

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTranslatedHardsub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixture")
	}
	bin := t.TempDir()
	r := &Runner{ToolsDir: bin}
	if ok, err := r.FFmpegSupportsSubtitles(t.Context()); err != nil || !ok {
		t.Skip("requires FFmpeg subtitles filter")
	}
	if _, err := r.ToolPath("ffprobe"); err != nil {
		t.Skip("requires ffprobe")
	}
	_, err := r.run(t.Context(), "ffmpeg", bin, []string{"-f", "lavfi", "-i", "color=black:s=640x360:d=1", "-c:v", "libx264", "-movflags", "+faststart", "sample.mp4"})
	if err != nil {
		t.Skip("requires libx264 and lavfi", err)
	}
	const script = `#!/bin/sh
case " $* " in
 *' --dump-json '*) echo '{"title":"Talk","language":"en","subtitles":{"en":[{}]}}' ;;
 *' --skip-download '*) printf 'WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n' > caption.en.vtt ;;
 *) cp "$(dirname "$0")/sample.mp4" video.mp4 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, position := range []string{"top", "bottom"} {
		c := Context{Folder: t.TempDir()}
		o := TranslationOptions{URL: "https://example.test/watch", Target: "ja", Position: position, KeepVideo: true, KeepOriginal: true, KeepSubtitles: true, Format: "vtt"}
		s, err := r.TranslationSource(t.Context(), c, o, true)
		if err != nil {
			t.Fatal(err)
		}
		lines := []string{"Hello こんにちは"}
		files, err := r.SaveTranslation(t.Context(), c, o, s, lines, true)
		if err != nil || !slices.Equal(files, []string{"Talk.en.vtt", "Talk.ja.hardsub.mp4", "Talk.ja.vtt", "Talk.mp4"}) {
			t.Fatal(files, err)
		}
		data, err := os.ReadFile(filepath.Join(c.Folder, "Talk.ja.vtt"))
		if err != nil || !strings.Contains(string(data), "00:00:00.000 --> 00:00:01.000\nHello こんにちは") {
			t.Fatal(string(data), err)
		}
		// On a black frame the only bright pixels must be in the requested half.
		pixels, err := r.run(t.Context(), "ffmpeg", c.Folder, []string{"-v", "error", "-i", "Talk.ja.hardsub.mp4", "-frames:v", "1", "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1"})
		if err != nil || len(pixels) != 640*360 {
			t.Fatal(len(pixels), err)
		}
		bright := 0
		for i, p := range pixels {
			if p > 128 {
				bright++
				if (i < len(pixels)/2) != (position == "top") {
					t.Fatal("wrong placement", position, i)
				}
			}
		}
		if bright == 0 {
			t.Fatal("no rendered subtitles")
		}
		o.KeepOriginal = false
		if _, err = r.SaveTranslation(t.Context(), c, o, s, []string{"Changed"}, false); !errors.Is(err, errOutputConflict) {
			t.Fatal(err)
		}
	}
}

func TestTranslationClipBoundaries(t *testing.T) {
	for _, o := range []TranslationOptions{{Start: "5"}, {Start: "5", End: "5"}, {Start: "5", End: "4"}, {End: "1:61"}} {
		if _, err := o.clipOptions(); err == nil {
			t.Fatal(o)
		}
	}
	clip, err := (TranslationOptions{End: "1:08.2"}).clipOptions()
	if err != nil || clip.Start != "0" || clip.End != "68.2" {
		t.Fatal(clip, err)
	}
	cues := parseCaptionTranscript("WEBVTT\n\n00:58.000 --> 01:00.001\nBefore\n\n00:59.999 --> 01:02.455\nLeft\n\n01:08.199 --> 01:09.000\nRight\n\n01:08.200 --> 01:10.000\nAfter\n", false).cues
	s := TranslationSource{cues: cues}
	clip.Start = "60.001"
	if err := s.trimToClip(clip); err != nil {
		t.Fatal(err)
	}
	data, err := s.render([]string{"Left", "Right"}, "srt")
	if err != nil || string(data) != "1\n00:00:00,000 --> 00:00:02,454\nLeft\n\n2\n00:00:08,198 --> 00:00:08,199\nRight\n\n" {
		t.Fatal(string(data), err)
	}
	empty := TranslationSource{cues: cues}
	if err := empty.trimToClip(&DownloadOptions{Start: "0", End: "10"}); err == nil {
		t.Fatal("empty clip accepted")
	}
}

func TestTranslationClipDownload(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe", "yt-dlp"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("requires " + name)
		}
	}
	r := new(Runner)
	if ok, err := r.FFmpegSupportsSubtitles(t.Context()); err != nil || !ok {
		t.Skip("requires subtitles filter")
	}
	root := t.TempDir()
	src := filepath.Join(root, "sample.mp4")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=640x360:duration=3", "-f", "lavfi", "-i", "sine=duration=3", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart", src).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer srv.Close()
	o := TranslationOptions{URL: srv.URL + "/sample.mp4", Start: "1.2", End: "2.2", Target: "en", Position: "top", KeepVideo: true}
	clip, err := o.clipOptions()
	if err != nil {
		t.Fatal(err)
	}
	source := TranslationSource{stem: "Talk", Track: Track{Code: "ja"}, cues: parseCaptionTranscript("WEBVTT\n\n00:01.100 --> 00:02.300\nこんにちは\n", false).cues}
	if err = source.trimToClip(clip); err != nil {
		t.Fatal(err)
	}
	c := Context{Folder: t.TempDir()}
	files, err := r.SaveTranslation(t.Context(), c, o, source, []string{"Hello"}, true)
	if err != nil || !slices.Equal(files, []string{"Talk [clip 1.2-2.2].en.hardsub.mp4", "Talk [clip 1.2-2.2].mp4"}) {
		t.Fatal(files, err)
	}
	for _, name := range files {
		data, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", filepath.Join(c.Folder, name)).Output()
		if err != nil {
			t.Fatal(err)
		}
		duration, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
		if err != nil || duration < 0.9 || duration > 1.15 {
			t.Fatal(name, duration, err)
		}
	}
}
