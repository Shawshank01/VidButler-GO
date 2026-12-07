package media

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func conversionFixture(t *testing.T) *Runner {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	for tool, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --dump-single-json '*) printf '%s\n' '{"subtitles":{"en":[{"name":"English"}]}}'; exit ;;
  *' --write-info-json '*) printf '{}\n' > 1.info.json; printf '1\t"Talk.mp4"\n'; exit ;;
esac
case " $* " in
  *' --skip-download '*) ;;
  *) printf 'source' > Talk.mp4 ;;
esac
test -f Talk.en.vtt || printf 'WEBVTT\n' > Talk.en.vtt
test -f Talk.jpg || printf 'cover' > Talk.jpg`,
		"ffprobe": `printf '%s\n' '{"streams":[{"width":640,"height":480}]}'`,
		"ffmpeg": `case " $* " in
  *' -filters '*) printf ' .. subtitles V->V Render text subtitles\n'; exit ;;
esac
for output do :; done
printf 'encoded' > "$output"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return &Runner{ToolsDir: tools}
}

func TestAIHardsubSeparatesNewReusedAndFinishedFiles(t *testing.T) {
	r := conversionFixture(t)
	const output = "Talk_H264.mp4"
	for _, tc := range []struct {
		name                string
		present             []string
		temporary, existing []string
	}{
		{"fresh folder", nil, []string{"Talk.en.vtt", "Talk.jpg", "Talk.mp4"}, nil},
		{"pre-existing video", []string{"Talk.mp4"}, []string{"Talk.en.vtt", "Talk.jpg"}, []string{"Talk.mp4"}},
		{"fully pre-existing including output", []string{"Talk.mp4", "Talk.en.vtt", "Talk.jpg", output}, nil, []string{"Talk.mp4", "Talk.en.vtt", "Talk.jpg"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const url = "https://example.test/video"
			folder := t.TempDir()
			contents := map[string]string{"Talk.mp4": "source", "Talk.en.vtt": "WEBVTT\n", "Talk.jpg": "cover", output: "encoded"}
			for _, name := range tc.present {
				if err := os.WriteFile(filepath.Join(folder, name), []byte(contents[name]), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := r.HardsubConversion(t.Context(), Context{Folder: folder}, url, "en", "h264", "bottom")
			if err != nil || result.File != output || !slices.Equal(result.Files, []string{output}) ||
				!slices.Equal(result.Temporary, tc.temporary) || !slices.Equal(result.Existing, tc.existing) {
				t.Fatal(result, err)
			}
			for name, want := range contents {
				if got, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(got) != want {
					t.Fatal(name, string(got), err)
				}
			}
		})
	}
}

func TestAIReencodeReportsRetainedOriginalsAndProtectsUnrelatedOutput(t *testing.T) {
	r := conversionFixture(t)
	for _, source := range []string{"clip.mkv", "clip.mp4"} {
		t.Run(source, func(t *testing.T) {
			folder := t.TempDir()
			c := Context{Folder: folder}
			for name, body := range map[string]string{source: "original", "clip.jpg": "cover"} {
				if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if source != "clip.mp4" {
				output := filepath.Join(folder, "clip.mp4")
				if err := os.WriteFile(output, []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := r.ReencodeConversion(t.Context(), c, source); err != errOutputConflict {
					t.Fatal(err)
				}
				if body, err := os.ReadFile(output); err != nil || string(body) != "unrelated" {
					t.Fatal(string(body), err)
				}
				if err := os.Remove(output); err != nil {
					t.Fatal(err)
				}
			}
			result, err := r.ReencodeConversion(t.Context(), c, source)
			want := []string{"clip.jpg"}
			if source != "clip.mp4" {
				want = []string{source, "clip.jpg"}
			}
			if err != nil || result.File != "clip.mp4" || !slices.Equal(result.Files, []string{"clip.mp4"}) ||
				!slices.Equal(result.Temporary, want) || !slices.Equal(result.Existing, want) {
				t.Fatal(result, err)
			}
		})
	}
}
