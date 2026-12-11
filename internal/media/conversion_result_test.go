package media

import (
	"context"
	"errors"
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
  *' --dump-json '*) printf '%s\n' '{"subtitles":{"en":[{"name":"English"}]}}'; exit ;;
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
  *' -filter:v:0 '*)
    test "$(cat)" = source && test "$(cat caption.vtt)" = WEBVTT || exit 1
    for arg do
      case "$arg" in
        *.jpg) test "$(cat "$arg")" = cover || exit 1 ;;
      esac
    done ;;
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

func TestAIHardsubUsesFreshInputsAndPreservesExistingFiles(t *testing.T) {
	r := conversionFixture(t)
	const output = "Talk_en_H264.mp4"
	for _, tc := range []struct {
		name                string
		present             map[string]string
		temporary, existing []string
	}{
		{"fresh folder", nil, []string{"Talk.en.vtt", "Talk.jpg", "Talk.mp4"}, nil},
		{"different video and cover", map[string]string{"Talk.mp4": "older-720p", "Talk.jpg": "old-cover"}, []string{"Talk.en.vtt"}, []string{"Talk.jpg", "Talk.mp4"}},
		{"different video, captions and cover", map[string]string{"Talk.mp4": "older-720p", "Talk.en.vtt": "edited captions", "Talk.jpg": "old-cover"}, nil, []string{"Talk.en.vtt", "Talk.jpg", "Talk.mp4"}},
		{"fully pre-existing including identical output", map[string]string{"Talk.mp4": "source", "Talk.en.vtt": "WEBVTT\n", "Talk.jpg": "cover", output: "encoded"}, nil, []string{"Talk.en.vtt", "Talk.jpg", "Talk.mp4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const url = "https://example.test/video"
			folder := t.TempDir()
			contents := map[string]string{"Talk.mp4": "source", "Talk.en.vtt": "WEBVTT\n", "Talk.jpg": "cover", output: "encoded"}
			for name, body := range tc.present {
				if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				contents[name] = body
			}
			result, err := r.HardsubConversion(t.Context(), Context{Folder: folder}, url, "en", "h264", "bottom")
			slices.Sort(result.Existing)
			if err != nil || result.File != output || !slices.Equal(result.Files, []string{output}) ||
				!slices.Equal(result.Temporary, tc.temporary) || !slices.Equal(result.Existing, tc.existing) {
				t.Fatal(result, err)
			}
			for name, want := range contents {
				if got, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(got) != want {
					t.Fatal(name, string(got), err)
				}
			}
			if entries, err := os.ReadDir(folder); err != nil || len(entries) != len(contents) {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestAIHardsubPreservesDifferentFinishedOutput(t *testing.T) {
	r := conversionFixture(t)
	folder := t.TempDir()
	const output = "Talk_en_H264.mp4"
	if err := os.WriteFile(filepath.Join(folder, output), []byte("prior output"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := r.HardsubConversion(t.Context(), Context{Folder: folder}, "https://example.test/video", "en", "h264", "bottom")
	if !errors.Is(err, errOutputConflict) {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if got, err := os.ReadFile(filepath.Join(folder, output)); err != nil || string(got) != "prior output" {
		t.Fatal(string(got), err)
	}
}

type cancelAfterFileIsSaved struct {
	context.Context
	cancel context.CancelFunc
	path   string
}

func (c cancelAfterFileIsSaved) Err() error {
	if _, err := os.Lstat(c.path); err == nil {
		c.cancel()
	}
	return c.Context.Err()
}

func TestAIHardsubPublicationRollsBackOnCancellation(t *testing.T) {
	folder := t.TempDir()
	const finished = "Talk_en_H264.mp4"
	const original = "Talk.mp4"
	const caption = "Talk.en.vtt"
	stage, err := os.MkdirTemp(folder, ".vidbutler-")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{finished, original, caption} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte("staged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, original), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var existing []string
	ctxAfterSave := cancelAfterFileIsSaved{ctx, cancel, filepath.Join(folder, caption)}
	_, err = publishHardsubFiles(ctxAfterSave, root, stage, entries, finished, &existing)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, name := range []string{finished, caption} {
		if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s was left by the cancelled batch: %v", name, err)
		}
	}
	if got, err := root.ReadFile(original); err != nil || string(got) != "original" {
		t.Fatal(string(got), err)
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
