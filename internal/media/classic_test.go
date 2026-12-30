package media

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassicHardsubChecksFFmpegBeforeDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	toolsDir := t.TempDir()
	folder := t.TempDir()
	writeTool := func(t *testing.T, name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(toolsDir, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeTool(t, "yt-dlp", `: > "$0.called"
exit 1`)
	r := Runner{ToolsDir: toolsDir}
	for _, tc := range []struct {
		name, script string
		missing      bool
	}{
		{"missing filter", `printf 'Filters:\n .. ass V->V Render ASS subtitles\n'`, true},
		{"FFmpeg failed", "exit 42", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeTool(t, "ffmpeg", tc.script)
			result, err := r.ClassicHardsubConfirm(t.Context(), Context{Folder: folder}, "https://example.test/video", "en", "manual", "h264", "bottom", nil)
			if len(result.Files) != 0 || err == nil || errors.Is(err, errMissingSubtitlesFilter) != tc.missing {
				t.Fatal(result, err)
			}
			if tc.missing && runtime.GOOS == "darwin" && !strings.Contains(err.Error(), "brew install ffmpeg-full") {
				t.Fatal(err)
			}
			if !tc.missing {
				var exitErr *exec.ExitError
				if !strings.HasPrefix(err.Error(), "could not check FFmpeg subtitles support") || !errors.As(err, &exitErr) || exitErr.ExitCode() != 42 {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(filepath.Join(toolsDir, "yt-dlp.called")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("yt-dlp ran before the preflight passed: %v", err)
			}
		})
	}
	writeTool(t, "ffmpeg", `printf 'Filters:\n .. subtitles V->V Render text subtitles\n'`)
	if supported, err := r.FFmpegSupportsSubtitles(t.Context()); !supported || err != nil {
		t.Fatal(supported, err)
	}
}

func TestClassicHardsubEncoderFallbacks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	dir := t.TempDir()
	ffmpeg := filepath.Join(dir, "ffmpeg")
	for tool, script := range map[string]string{
		"ffprobe": `printf '%s\n' '{"streams":[{"width":641,"height":481}]}'`,
		"ffmpeg": `printf '%s\n' "$*" >> "$0.args"
case " $* " in
  *' -c:v:0 h264_videotoolbox '*) printf '[h264_videotoolbox @ 0x1] Could not initialize encoder\n' >&2; exit 1 ;;
  *' -c:v:0 hevc_videotoolbox '*) printf '[hevc_videotoolbox @ 0x1] Could not initialize encoder\n' >&2; exit 1 ;;
esac
case " $* " in
  *' -c:a aac_at '*) printf 'Unknown encoder aac_at\n' >&2; exit 1 ;;
  *' -c:a libfdk_aac '*) printf '[libfdk_aac @ 0x1] Unable to initialize the encoder\n' >&2; exit 1 ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	input, err := os.Create(filepath.Join(dir, "input.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	for _, tc := range []struct{ codec, encoder, pixFmt string }{
		{"h264", "libx264", "yuv420p"},
		{"hevc", "libx265", "p010le"},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			if err := os.WriteFile(ffmpeg+".args", nil, 0600); err != nil {
				t.Fatal(err)
			}
			var progress []string
			r := Runner{ToolsDir: dir, OnProgress: func(message string) { progress = append(progress, message) }}
			if err := r.encodeClassic(t.Context(), dir, input, "output.mp4", "", "caption.vtt", tc.codec, "bottom"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(ffmpeg + ".args")
			if err != nil {
				t.Fatal(err)
			}
			attempts := strings.Split(strings.TrimSpace(string(data)), "\n")
			last := attempts[len(attempts)-1]
			const padFilter = "pad=ceil(iw/2)*2:ceil(ih/2)*2,subtitles=caption.vtt"
			if !strings.Contains(last, "-c:v:0 "+tc.encoder+" ") || !strings.Contains(last, "-pix_fmt:v:0 "+tc.pixFmt+" ") ||
				!strings.Contains(last, "-filter:v:0 "+padFilter) || !strings.Contains(last, "-c:a aac ") {
				t.Fatal(string(data))
			}
			if runtime.GOOS == "darwin" {
				if len(progress) != 1 || !strings.Contains(progress[0], "VideoToolbox failed") || !strings.Contains(progress[0], tc.encoder) {
					t.Fatal(progress)
				}
				if !strings.Contains(attempts[0], "-c:v:0 "+tc.codec+"_videotoolbox ") || strings.Contains(attempts[0], padFilter) {
					t.Fatal(attempts[0])
				}
			} else if len(progress) != 0 {
				t.Fatal(progress)
			}
		})
	}
}

func TestClassicSubtitleRequiresSavedTrack(t *testing.T) {
	testSubtitleRequiresSavedTrack(t, true)
}

func TestAISubtitleRequiresSavedTrack(t *testing.T) {
	testSubtitleRequiresSavedTrack(t, false)
}

func testSubtitleRequiresSavedTrack(t *testing.T, classic bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	for _, tc := range []struct {
		name, script, errorText string
		unavailable             bool
	}{
		{"missing on stdout", `printf '[info] There are no subtitles for the requested languages\n'`, "", true},
		{"missing on stderr", "printf 'ERROR: There are no subtitles for the requested languages\\n' >&2\nexit 1", "", true},
		{"silent empty output", "exit 0", "subtitle file was not saved", false},
		{"yt-dlp failed", "exit 1", "yt-dlp failed", false},
		{"only another track", `printf 'WEBVTT\n' > 'fixture.en-US.vtt'`, "subtitle file was not saved", false},
		{"empty VTT", `: > 'fixture.en.vtt'`, "subtitle file was not saved", false},
		{"saved selected track", `printf 'WEBVTT\n' > 'fixture.en.vtt'`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := t.TempDir()
			script := `case " $* " in
  *' --dump-json '*) printf '%s\n' '{"subtitles":{"en":[{"name":"English"}]}}'; exit ;;
esac
` + tc.script
			if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			folder := t.TempDir()
			// A stale VTT in the destination is not proof this operation saved it.
			path := filepath.Join(folder, "fixture.en.vtt")
			if classic || tc.unavailable || tc.errorText != "" {
				if err := os.WriteFile(path, []byte("old subtitle"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r := Runner{ToolsDir: tools}
			c := Context{Folder: folder}
			const url = "https://example.test/video"
			var files []string
			var err error
			if classic {
				files, err = r.ClassicSubtitle(t.Context(), c, url, "en", "manual")
			} else {
				files, err = r.fetch(t.Context(), c, "download_subtitles", DownloadOptions{URL: url, Lang: "en"}, nil)
			}
			if tc.unavailable || tc.errorText != "" {
				if len(files) != 0 || err == nil || errors.Is(err, ErrSubtitleUnavailable) != tc.unavailable ||
					(tc.errorText != "" && !strings.Contains(err.Error(), tc.errorText)) {
					t.Fatal(files, err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "old subtitle" {
					t.Fatal(string(data), err)
				}
				return
			}
			if err != nil || !slices.Equal(files, []string{"fixture.en.vtt"}) {
				t.Fatal(files, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "WEBVTT\n" {
				t.Fatal(string(data), err)
			}
			if !classic {
				files, err := r.fetch(t.Context(), c, "download_subtitles", DownloadOptions{URL: url, Lang: "en"}, nil)
				if len(files) != 0 || err == nil || !strings.Contains(err.Error(), "destination already exists") {
					t.Fatal(files, err)
				}
			}
		})
	}
}

func TestClassicWorkflows(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe", "yt-dlp"} {
		if _, e := exec.LookPath(bin); e != nil {
			t.Skip("requires " + bin)
		}
	}
	src := t.TempDir()
	video := filepath.Join(src, "sample.mp4")
	jpg := filepath.Join(src, "cover.jpg")
	ff := func(args ...string) {
		if b, e := exec.Command("ffmpeg", append([]string{"-v", "error"}, args...)...).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	ff("-f", "lavfi", "-i", "color=black:s=320x180:r=24:d=1", "-c:v", "libx264", video)
	ff("-i", video, "-frames:v", "1", jpg)
	webm := filepath.Join(src, "audio.webm")
	ff("-f", "lavfi", "-i", "sine=duration=0.25", "-c:a", "libvorbis", webm)
	mux := http.NewServeMux()
	for _, path := range []string{"/Caf%C3%A9%20example.mp4", "/video.mp4"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, q *http.Request) { http.ServeFile(w, q, video) })
	}
	mux.HandleFunc("/audio.webm", func(w http.ResponseWriter, q *http.Request) {
		// Avoid relying on the host's MIME database for audio-only WebM.
		w.Header().Set("Content-Type", "audio/webm")
		http.ServeFile(w, q, webm)
	})
	mux.HandleFunc("/cover.jpg", func(w http.ResponseWriter, q *http.Request) { http.ServeFile(w, q, jpg) })
	mux.HandleFunc("/video.html", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<meta charset="utf-8"><title>Café captioned video</title><video src="/video.mp4" poster="/cover.jpg"><track src="/en.vtt" kind="subtitles" srclang="en" label="English"></video>`))
	})
	var corrected atomic.Bool
	mux.HandleFunc("/en.vtt", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/vtt")
		caption := "Test"
		if corrected.Load() {
			caption = "Corrected caption"
		}
		fmt.Fprintf(w, "WEBVTT\n\n00:00:00.000 --> 00:00:00.750\n%s\n", caption)
	})
	mux.HandleFunc("/playlist.html", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<title>Two entries</title><video src="/video.mp4"><track src="/en.vtt" kind="subtitles" srclang="en"></video><video src="/Caf%C3%A9%20example.mp4"></video>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	folder := t.TempDir()
	c := Context{Folder: folder}
	var progress []string
	r := Runner{OnProgress: func(s string) { progress = append(progress, s) }}
	link := srv.URL + "/Caf%C3%A9%20example.mp4"
	t.Run("thumbnail without a poster", func(t *testing.T) {
		files, err := r.ClassicThumbnailConfirm(t.Context(), c, link, nil)
		if err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
		entries, err := os.ReadDir(folder)
		if err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
		files, err = r.ClassicThumbnailConfirm(t.Context(), c, srv.URL+"/missing.mp4", nil)
		if err == nil || !strings.Contains(err.Error(), "404") || len(files) != 0 {
			t.Fatal(files, err)
		}
	})
	result, e := r.ClassicDownloadConfirm(t.Context(), c, link, "", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(result.Files) != 1 {
		t.Fatal(result)
	}
	name := result.Files[0]
	if !strings.Contains(name, "Café example") {
		t.Fatal(name)
	}
	result, e = r.ClassicDownloadConfirm(t.Context(), c, link, "", true, nil)
	if e != nil || !strings.Contains(strings.Join(result.Messages, " "), "already been downloaded") {
		t.Fatal(result, e)
	}
	_, e = r.ClassicDownloadConfirm(t.Context(), c, srv.URL+"/missing.mp4", "", false, nil)
	if e == nil || !strings.Contains(e.Error(), "404") {
		t.Fatal(e)
	}
	cover, e := os.ReadFile(jpg)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(folder, strings.TrimSuffix(name, ".mp4")+".jpg"), cover, 0600); e != nil {
		t.Fatal(e)
	}
	out, art, e := r.reencode(t.Context(), c, name, true, nil)
	if e != nil || art == nil || out != name {
		t.Fatal(out, art, e)
	}
	checkArt := func(path string) {
		b, e := exec.Command("ffprobe", "-v", "error", "-select_streams", "v", "-show_entries", "stream_disposition=attached_pic", "-of", "csv=p=0", filepath.Join(folder, path)).Output()
		if e != nil || !slices.Contains(strings.Fields(string(b)), "1") {
			t.Fatal(path, string(b), e)
		}
	}
	checkArt(out)
	// Re-encoding a retained non-MP4 source replaces only its corresponding output.
	mkv := filepath.Join(folder, strings.TrimSuffix(name, ".mp4")+".mkv")
	ff("-i", video, "-c", "copy", mkv)
	mp4 := filepath.Join(folder, name)
	if e = os.WriteFile(mp4, []byte("previous encode"), 0600); e != nil {
		t.Fatal(e)
	}
	out, _, e = r.reencode(t.Context(), c, filepath.Base(mkv), true, nil)
	if e != nil || out != name {
		t.Fatal(out, e)
	}
	checkArt(name)
	if _, e = os.Stat(mkv); e != nil {
		t.Fatal(e)
	}

	playlistURL := srv.URL + "/playlist.html"
	table, e := r.FormatTableConfirm(t.Context(), c, playlistURL, nil)
	if e != nil || strings.Count(table, "[info] Available formats for ") != 2 || strings.Contains(table, "[generic]") || strings.Contains(table, "[download]") {
		t.Fatal(table, e)
	}
	info, e := r.Info(t.Context(), c, playlistURL)
	if e != nil || !info.OK || info.Title != "Two entries (1)" {
		t.Fatal(info, e)
	}
	playlistListing, e := r.ListFormats(t.Context(), c, playlistURL)
	if e != nil || len(playlistListing.Formats) != 1 || strings.Count(playlistListing.Table, "ID EXT") != 1 {
		t.Fatal(playlistListing, e)
	}
	playlistCode := playlistListing.Formats[0].Code
	selected, e := r.classicFormat(t.Context(), c, playlistURL, playlistCode)
	if e != nil || selected.Code != playlistCode || selected.Extension != "mp4" {
		t.Fatal(selected, e)
	}
	firstTracks, e := r.ClassicTracks(t.Context(), c, playlistURL)
	if e != nil || len(firstTracks) != 1 || firstTracks[0].Code != "en" || firstTracks[0].Type != "manual" {
		t.Fatal(firstTracks, e)
	}
	transcript, e := r.TimedTranscript(t.Context(), c, playlistURL, "en")
	if e != nil || strings.TrimSpace(string(transcript.Text)) != "[00:00:00.000–00:00:00.750] Test" {
		t.Fatal(transcript, e)
	}
	beforePlaylist := len(progress)
	playlist, e := r.ClassicDownloadConfirm(t.Context(), c, playlistURL, playlistCode, true, nil)
	if e != nil || len(playlist.Files) != 2 || playlist.Files[0] == playlist.Files[1] || !slices.Equal(playlist.ReencodeFiles, playlist.Files) {
		t.Fatal(playlist, e)
	}
	for _, position := range []string{`"current":1,"total":2,"index":1`, `"current":2,"total":2,"index":2`} {
		if !slices.ContainsFunc(progress[beforePlaylist:], func(line string) bool {
			return strings.Contains(line, position) && strings.Contains(line, "Two entries")
		}) {
			t.Errorf("missing position %s in %v", position, progress[beforePlaylist:])
		}
	}
	page := srv.URL + "/video.html"
	listing, e := r.ListFormats(t.Context(), c, page)
	if e != nil || len(listing.Formats) == 0 || !strings.Contains(listing.Table, "EXT") || strings.Contains(listing.Table, `"formats":`) {
		t.Fatal(listing, e)
	}
	thumbs, e := r.ClassicThumbnailConfirm(t.Context(), c, page, nil)
	if e != nil || len(thumbs) != 1 || !strings.Contains(thumbs[0], "Café captioned video") {
		t.Fatal(thumbs, e)
	}
	updated := filepath.Join(src, "updated.jpg")
	ff("-f", "lavfi", "-i", "color=red:s=320x180", "-frames:v", "1", updated)
	if e = os.Rename(updated, jpg); e != nil {
		t.Fatal(e)
	}
	again, e := r.ClassicThumbnailConfirm(t.Context(), c, page, nil)
	if e != nil || !slices.Equal(thumbs, again) {
		t.Fatal(again, e)
	}
	got, e := os.ReadFile(filepath.Join(folder, thumbs[0]))
	want, readErr := os.ReadFile(jpg)
	if e != nil || readErr != nil || !bytes.Equal(got, want) || bytes.Equal(got, cover) {
		t.Fatal("thumbnail did not refresh", e, readErr)
	}
	source, e := r.ClassicDownloadConfirm(t.Context(), c, page, "", true, nil)
	if e != nil || len(source.ReencodeFiles) != 1 || source.ReencodeFiles[0] == "" || !slices.Equal(source.Existing, thumbs) {
		t.Fatal(source, e)
	}
	audioURL := srv.URL + "/audio.webm"
	formats, e := r.Formats(t.Context(), c, audioURL)
	if e != nil || len(formats) == 0 {
		t.Fatal(formats, e)
	}
	code := formats[0].Code
	// A generic HTTP server cannot advertise codecs. Supply the same format
	// table a provider exposes for its audio-only Vorbis stream.
	r.formatTable, r.formatURL, r.formatContext = code+" webm audio only │ vorbis", audioURL, c
	audio, e := r.ClassicDownloadConfirm(t.Context(), c, audioURL, code, false, nil)
	if e != nil || len(audio.Files) != 1 || !strings.HasSuffix(audio.Files[0], ".ogg") {
		t.Fatal(audio, e)
	}
	repeat, e := r.ClassicDownloadConfirm(t.Context(), c, audioURL, code, false, nil)
	if e != nil || !slices.Equal(audio.Files, repeat.Files) || !slices.Equal(audio.Files, repeat.Existing) || !strings.Contains(strings.Join(repeat.Messages, " "), "already been downloaded") {
		t.Fatal(repeat, e)
	}
	tracks, e := r.ClassicTracks(t.Context(), c, srv.URL+"/video.html")
	if e != nil || len(tracks) != 1 || tracks[0].Type != "manual" {
		t.Fatal(tracks, e)
	}
	subs, e := r.ClassicSubtitle(t.Context(), c, srv.URL+"/video.html", tracks[0].Code, tracks[0].Type)
	if e != nil || len(subs) != 1 || !strings.HasSuffix(subs[0], ".en.vtt") {
		t.Fatal(subs, e)
	}
	freshRes, e := r.ClassicHardsubConfirm(t.Context(), Context{Folder: t.TempDir()}, page, tracks[0].Code, tracks[0].Type, "h264", "top", nil)
	if e != nil || len(freshRes.Files) != 4 || len(freshRes.Existing) != 0 || !strings.HasSuffix(freshRes.Output, "_en_H264_TOP.mp4") {
		t.Fatal(freshRes, e)
	}
	corrected.Store(true)
	again, e = r.ClassicSubtitle(t.Context(), c, page, tracks[0].Code, tracks[0].Type)
	if e != nil || !slices.Equal(subs, again) {
		t.Fatal(again, e)
	}
	vtt, e := os.ReadFile(filepath.Join(folder, subs[0]))
	if e != nil || !bytes.Contains(vtt, []byte("Corrected caption")) {
		t.Fatal("subtitle did not refresh", e)
	}
	before := map[string]os.FileInfo{}
	for _, name := range []string{thumbs[0], source.ReencodeFiles[0], subs[0]} {
		before[name], e = os.Stat(filepath.Join(folder, name))
		if e != nil {
			t.Fatal(e)
		}
	}
	partialFolder := t.TempDir()
	existingVideo := filepath.Join(partialFolder, source.ReencodeFiles[0])
	videoBytes, e := os.ReadFile(filepath.Join(folder, source.ReencodeFiles[0]))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(existingVideo, videoBytes, 0600); e != nil {
		t.Fatal(e)
	}
	partialRes, e := r.ClassicHardsubConfirm(t.Context(), Context{Folder: partialFolder}, page, tracks[0].Code, tracks[0].Type, "h264", "bottom", nil)
	if e != nil || len(partialRes.Files) != 3 || slices.Contains(partialRes.Files, source.ReencodeFiles[0]) || !slices.Equal(partialRes.Existing, []string{source.ReencodeFiles[0]}) {
		t.Fatal(partialRes, e)
	}
	hardsubRes, e := r.ClassicHardsubConfirm(t.Context(), c, page, tracks[0].Code, tracks[0].Type, "h264", "bottom", nil)
	files := hardsubRes.Files
	if e != nil || len(files) != 1 || !strings.HasSuffix(files[0], "_en_H264.mp4") || hardsubRes.Output != files[0] || len(hardsubRes.Existing) != 3 {
		t.Fatal(hardsubRes, e)
	}
	for _, want := range []string{thumbs[0], source.ReencodeFiles[0], subs[0]} {
		if !slices.Contains(hardsubRes.Existing, want) {
			t.Fatalf("missing pre-existing %q in %v", want, hardsubRes.Existing)
		}
	}
	checkArt(files[0])
	checkPosition := func(output string, top bool) {
		frame, e := exec.Command("ffmpeg", "-v", "error", "-ss", "0.3", "-i", filepath.Join(folder, output), "-map", "0:V:0", "-frames:v", "1", "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1").Output()
		if e != nil || len(frame) != 320*180 {
			t.Fatal("decode captioned frame", len(frame), e)
		}
		var upper, lower int
		for i, p := range frame {
			if p > 140 {
				if i < len(frame)/2 {
					upper++
				} else {
					lower++
				}
			}
		}
		if upper == lower || (upper > lower) != top {
			t.Fatal("caption position", output, top, upper, lower)
		}
	}
	checkPosition(files[0], false)
	rerun, e := r.ClassicHardsubConfirm(t.Context(), c, page, tracks[0].Code, tracks[0].Type, "h264", "top", nil)
	if e != nil || len(rerun.Files) != 1 || !strings.HasSuffix(rerun.Files[0], "_en_H264_TOP.mp4") || rerun.Files[0] == files[0] {
		t.Fatal(rerun, e)
	}
	checkPosition(rerun.Files[0], true)
	checkPosition(files[0], false)
	rerunAgain, e := r.ClassicHardsubConfirm(t.Context(), c, page, tracks[0].Code, tracks[0].Type, "h264", "top", nil)
	if e != nil || !slices.Equal(rerun.Files, rerunAgain.Files) {
		t.Fatal(rerunAgain, e)
	}
	for name, st := range before {
		now, e := os.Stat(filepath.Join(folder, name))
		if e != nil || !os.SameFile(st, now) || !st.ModTime().Equal(now.ModTime()) {
			t.Fatal("pre-existing input changed", name, e)
		}
	}

	if !slices.ContainsFunc(progress, func(s string) bool { return strings.HasPrefix(s, "[ffmpeg]") }) {
		t.Fatal(progress)
	}
}
func TestClassicChoiceRules(t *testing.T) {
	tracks := map[string]json.RawMessage{"en": json.RawMessage(`[{"name":"English"}]`)}
	m := metadata{Subtitles: tracks, Language: "en-US", Automatic: map[string]json.RawMessage{"en-orig": json.RawMessage(`[{"name":"English (original)"}]`), "fr-orig": json.RawMessage(`[{}]`)}}
	if got := classicTracks(m); len(got) != 1 || got[0] != (ClassicTrack{"en", "English", "manual"}) {
		t.Fatal(got)
	}
	m.Subtitles = nil
	if got := classicTracks(m); len(got) != 1 || got[0] != (ClassicTrack{"en-orig", "English", "auto-original"}) {
		t.Fatal(got)
	}
	r := Runner{formatURL: "https://example.test", formatTable: "251 webm  audio only │ opus 128k"}
	f, e := r.classicFormat(context.Background(), Context{}, r.formatURL, "251")
	if e != nil || f.Audio != "opus" {
		t.Fatal(f, e)
	}
	if !validClassicSelector("bestvideo[height<=720]+bestaudio") ||
		!validClassicSelector("best[ext~='^mp4$']") ||
		validClassicSelector("--exec") || validClassicSelector("best\n") || validClassicSelector("a\x00b") {
		t.Fatal("format selector validation")
	}
	for _, tc := range []struct {
		video, lang, codec, position, want string
	}{
		{"clip.mp4", "zh-Hans", "h264", "", "clip_zh-Hans_H264.mp4"},
		{"clip.mp4", "zh-Hans", "h264", "bottom", "clip_zh-Hans_H264.mp4"},
		{"clip.mp4", "zh-Hans", "h264", "top", "clip_zh-Hans_H264_TOP.mp4"},
		{"clip.webm", "en", "hevc", "bottom", "clip_en_HEVC.mp4"},
		{"clip.webm", "en", "hevc", "top", "clip_en_HEVC_TOP.mp4"},
	} {
		if got := hardsubOutputName(tc.video, tc.lang, tc.codec, tc.position); got != tc.want {
			t.Errorf("hardsubOutputName(%q, %q, %q, %q) = %q, want %q", tc.video, tc.lang, tc.codec, tc.position, got, tc.want)
		}
	}
	longOut := hardsubOutputName(strings.Repeat("あ", 85)+".mp4", "zh-Hans", "h264", "top")
	if !validName(longOut) || len(longOut) > 255 || !strings.HasSuffix(longOut, "_zh-Hans_H264_TOP.mp4") {
		t.Fatalf("unexpected truncated hardsub output: %q (%d bytes)", longOut, len(longOut))
	}
}

func TestYouTubeSubtitleClientAndCookieFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://www.youtube.com/watch?v=8ZP5eqm4JqM", true},
		{"https://youtu.be/8ZP5eqm4JqM", true},
		{"https://music.youtube.com/watch?v=8ZP5eqm4JqM", true},
		{"https://www.youtube-nocookie.com/embed/8ZP5eqm4JqM", true},
		{"https://example.test/watch?v=8ZP5eqm4JqM", false},
		{"https://youtube.com.evil.test/watch?v=8ZP5eqm4JqM", false},
	} {
		if got := isYouTubeURL(tc.url); got != tc.want {
			t.Errorf("isYouTubeURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}

	const ytURL = "https://www.youtube.com/watch?v=8ZP5eqm4JqM"

	t.Run("web_embedded recovers manual tracks with cookies", func(t *testing.T) {
		tools := t.TempDir()
		script := `case " $* " in
  *' --dump-json '*)
    case " $* " in
      *' youtube:player_client=default,web_embedded '*)
        printf '%s\n' '{"language":"ja","subtitles":{"zh-Hans":[{"name":"Chinese (Simplified)"}],"en":[{"name":"English"}],"live_chat":[{}]},"automatic_captions":{"ja-orig":[{"name":"Japanese (Original)"}]}}'
        ;;
      *)
        printf '%s\n' '{"language":"ja","subtitles":{"live_chat":[{}]},"automatic_captions":{"ja-orig":[{"name":"Japanese (Original)"}]}}'
        ;;
    esac
    exit ;;
esac
case " $* " in
  *' youtube:player_client=default,web_embedded '*)
    case " $* " in
      *' -o caption.%(ext)s '*)
        printf 'WEBVTT\n\n00:00.000 --> 00:01.000\nManual line\n' > 'caption.zh-Hans.vtt'
        ;;
      *)
        printf 'WEBVTT\n\n00:00.000 --> 00:01.000\nManual line\n' > 'video.zh-Hans.vtt'
        ;;
    esac
    exit ;;
  *)
    printf '[info] There are no subtitles for the requested languages\n'
    exit 0 ;;
esac`
		if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		r := Runner{ToolsDir: tools}
		c := Context{Folder: t.TempDir(), Browser: "chrome"}

		tracks, err := r.ClassicTracks(t.Context(), c, ytURL)
		want := []ClassicTrack{
			{Code: "en", Name: "English", Type: "manual"},
			{Code: "zh-Hans", Name: "Chinese (Simplified)", Type: "manual"},
		}
		if err != nil || !slices.Equal(tracks, want) {
			t.Fatalf("ClassicTracks = %v, %v; want %v", tracks, err, want)
		}
		aiTracks, err := r.Tracks(t.Context(), c, ytURL)
		if err != nil || !slices.Equal(aiTracks, want) {
			t.Fatalf("Tracks = %v, %v; want %v", aiTracks, err, want)
		}
		files, err := r.ClassicSubtitle(t.Context(), c, ytURL, "zh-Hans", "manual")
		if err != nil || !slices.Equal(files, []string{"video.zh-Hans.vtt"}) {
			t.Fatalf("ClassicSubtitle = %v, %v", files, err)
		}
		dl, err := r.fetch(t.Context(), Context{Folder: t.TempDir(), Browser: "chrome"}, "download_subtitles", DownloadOptions{URL: ytURL, Lang: "zh-Hans"}, nil)
		if err != nil || !slices.Equal(dl, []string{"video.zh-Hans.vtt"}) {
			t.Fatalf("Fetch download_subtitles = %v, %v", dl, err)
		}
		transcript, err := r.TimedTranscript(t.Context(), c, ytURL, "zh-Hans")
		if err != nil || transcript.Track.Type != "manual" || !strings.Contains(string(transcript.Text), "Manual line") {
			t.Fatalf("TimedTranscript = %+v, %v", transcript, err)
		}
	})

	t.Run("unauthenticated fallback recovers manual tracks when cookie clients omit them", func(t *testing.T) {
		tools := t.TempDir()
		ytdlpScript := `case " $* " in
  *' --dump-json '*)
    case " $* " in
      *' --cookies-from-browser '*)
        printf '%s\n' '{"language":"ja","subtitles":{"live_chat":[{}]},"automatic_captions":{"ja-orig":[{"name":"Japanese (Original)"}]}}'
        ;;
      *)
        printf '%s\n' '{"language":"ja","subtitles":{"zh-Hans":[{"name":"Chinese (Simplified)"}]},"automatic_captions":{"ja-orig":[{"name":"Japanese (Original)"}]}}'
        ;;
    esac
    exit ;;
  *' --write-info-json '*)
    printf '{"id":"8ZP5eqm4JqM","title":"fixture"}' > '1.info.json'
    printf '1\t"fixture.mp4"\n'
    exit ;;
esac
case " $* " in
  *' --cookies-from-browser '*)
    case " $* " in
      *' --load-info-json '*)
        printf 'video' > 'fixture.mp4'
        printf 'jpg' > 'fixture.jpg'
        printf '[info] There are no subtitles for the requested languages\n'
        exit 0 ;;
      *)
        printf '[info] There are no subtitles for the requested languages\n'
        exit 0 ;;
    esac ;;
  *)
    case " $* " in
      *' -o caption.%(ext)s '*)
        printf 'WEBVTT\n\n00:00.000 --> 00:01.000\nFallback manual\n' > 'caption.zh-Hans.vtt'
        ;;
      *)
        printf 'WEBVTT\n\n00:00.000 --> 00:01.000\nFallback manual\n' > 'fixture.zh-Hans.vtt'
        ;;
    esac
    exit 0 ;;
esac`
		ffmpegScript := `case " $* " in
  *' -filters '*) printf 'Filters:\n .. subtitles V->V Render text subtitles\n'; exit 0 ;;
esac
for out do :; done
printf 'encoded' > "$out"`
		ffprobeScript := `printf '{"streams":[{"width":1280,"height":720}],"format":{"duration":"10"}}'`
		for name, script := range map[string]string{"yt-dlp": ytdlpScript, "ffmpeg": ffmpegScript, "ffprobe": ffprobeScript} {
			if err := os.WriteFile(filepath.Join(tools, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		r := Runner{ToolsDir: tools}
		c := Context{Folder: t.TempDir(), Browser: "chrome"}

		tracks, err := r.ClassicTracks(t.Context(), c, ytURL)
		want := []ClassicTrack{{Code: "zh-Hans", Name: "Chinese (Simplified)", Type: "manual"}}
		if err != nil || !slices.Equal(tracks, want) {
			t.Fatalf("ClassicTracks = %v, %v; want %v", tracks, err, want)
		}
		files, err := r.ClassicSubtitle(t.Context(), c, ytURL, "zh-Hans", "manual")
		if err != nil || !slices.Equal(files, []string{"fixture.zh-Hans.vtt"}) {
			t.Fatalf("ClassicSubtitle = %v, %v", files, err)
		}
		dl, err := r.fetch(t.Context(), Context{Folder: t.TempDir(), Browser: "chrome"}, "download_subtitles", DownloadOptions{URL: ytURL, Lang: "zh-Hans"}, nil)
		if err != nil || !slices.Equal(dl, []string{"fixture.zh-Hans.vtt"}) {
			t.Fatalf("Fetch download_subtitles = %v, %v", dl, err)
		}
		transcript, err := r.TimedTranscript(t.Context(), c, ytURL, "zh-Hans")
		if err != nil || transcript.Track.Type != "manual" || !strings.Contains(string(transcript.Text), "Fallback manual") {
			t.Fatalf("TimedTranscript = %+v, %v", transcript, err)
		}
		hardsub, err := r.ClassicHardsubConfirm(t.Context(), Context{Folder: t.TempDir(), Browser: "chrome"}, ytURL, "zh-Hans", "manual", "h264", "bottom", nil)
		if err != nil || hardsub.Output != "fixture_zh-Hans_H264.mp4" || !slices.Contains(hardsub.Files, "fixture_zh-Hans_H264.mp4") || !slices.Contains(hardsub.Files, "fixture.zh-Hans.vtt") {
			t.Fatalf("ClassicHardsubResult = %+v, %v", hardsub, err)
		}
		hardsubTop, err := r.ClassicHardsubConfirm(t.Context(), Context{Folder: t.TempDir(), Browser: "chrome"}, ytURL, "zh-Hans", "manual", "h264", "top", nil)
		if err != nil || hardsubTop.Output != "fixture_zh-Hans_H264_TOP.mp4" || !slices.Contains(hardsubTop.Files, "fixture_zh-Hans_H264_TOP.mp4") {
			t.Fatalf("ClassicHardsubResult top = %+v, %v", hardsubTop, err)
		}
	})

	t.Run("cookie access error is not masked and genuine auto-only keeps original track", func(t *testing.T) {
		tools := t.TempDir()
		script := `case " $* " in
  *' --cookies-from-browser chrome '*)
    if [ "$VIDBUTLER_TEST_COOKIE_DENIED" = "1" ]; then
      printf 'ERROR: could not copy the cookie database: Permission denied\n' >&2
      exit 1
    fi
    printf '%s\n' '{"language":"ja","subtitles":{"live_chat":[{}]},"automatic_captions":{"ja-orig":[{"name":"Japanese (Original)"}]}}'
    exit ;;
  *)
    printf 'ERROR: Sign in to confirm you are not a bot\n' >&2
    exit 1 ;;
esac`
		if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		r := Runner{ToolsDir: tools}
		c := Context{Folder: t.TempDir(), Browser: "chrome"}

		tracks, err := r.ClassicTracks(t.Context(), c, ytURL)
		want := []ClassicTrack{{Code: "ja-orig", Name: "Japanese", Type: "auto-original"}}
		if err != nil || !slices.Equal(tracks, want) {
			t.Fatalf("ClassicTracks auto fallback = %v, %v; want %v", tracks, err, want)
		}

		t.Setenv("VIDBUTLER_TEST_COOKIE_DENIED", "1")
		if _, err := r.ClassicTracks(t.Context(), c, ytURL); err == nil {
			t.Fatal("expected cookie access error")
		} else if access, ok := CookieAccessFromError(err); !ok || access.Browser != "Chrome" || !access.Denied {
			t.Fatalf("expected Chrome cookie access error, got %v", err)
		}
	})
}

func TestClassicDownloadEmptyPlan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	tools := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
  *' --write-info-json '*) printf '%s' "$VIDBUTLER_TEST_PLAN" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := Runner{ToolsDir: tools}
	c := Context{Folder: t.TempDir()}
	t.Setenv("VIDBUTLER_TEST_PLAN", " \r\n\t")
	if result, err := r.ClassicDownloadConfirm(t.Context(), c, "https://example.test/playlist", "", false, nil); err != nil || len(result.Files) != 0 {
		t.Fatal(result, err)
	}
	t.Setenv("VIDBUTLER_TEST_PLAN", "1\t\"../clip.mp4\"\n")
	if _, err := r.ClassicDownloadConfirm(t.Context(), c, "https://example.test/playlist", "", false, nil); err == nil || err.Error() != "invalid planned download filename" {
		t.Fatal(err)
	}
}

func TestClassicMixedPlaylistCodecs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixture")
	}
	bin := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
 *' --flat-playlist '*) echo '{"_type":"playlist","entries":[{},{},{}]}' ;;
 *' --dump-json '*) echo '{"formats":[{"format_id":"251","ext":"webm","vcodec":"none","acodec":"opus"}]}' ;;
 *' --write-info-json '*)
 echo '{"format_id":"251","ext":"webm","vcodec":"none","acodec":"opus"}' > 1.info.json
 echo '{"formats":[{"format_id":"251","ext":"webm","vcodec":"none","acodec":"vorbis.0"}]}' > 2.info.json
 echo '{"format_id":"251","ext":"webm","vcodec":"vp9","acodec":"opus"}' > 3.info.json
 printf '1\t"a.webm"\n2\t"b.webm"\n3\t"c.webm"\n' ;;
 *' --audio-format opus '*'1.info.json '*) echo opus > a.opus ;;
 *' --audio-format vorbis '*'2.info.json '*) echo vorbis > b.ogg ;;
 *' --audio-format '*) exit 2 ;;
 *' --format=bestaudio '*'1.info.json '*) echo opus > a.webm ;;
 *' --format=bestaudio '*'2.info.json '*) echo vorbis > b.webm ;;
 *'3.info.json '*) echo video > c.webm ;;
 *) exit 1 ;;
esac`
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := Runner{ToolsDir: bin}
	c := Context{Folder: t.TempDir()}
	want := []string{"a.opus", "b.ogg", "c.webm"}
	for pass := 0; pass < 2; pass++ {
		result, err := r.ClassicDownloadConfirm(t.Context(), c, "https://youtube.com/@creator", "251", false, func(PlaylistPrompt) (PlaylistChoice, error) { return PlaylistAll, nil })
		if err != nil || !slices.Equal(result.Files, want) || pass == 1 && !slices.Equal(result.Existing, want) {
			t.Fatal(pass, result, err)
		}
	}
	c.Folder = t.TempDir()
	result, err := r.ClassicDownloadConfirm(t.Context(), c, "https://youtube.com/@creator", "bestaudio", false, func(PlaylistPrompt) (PlaylistChoice, error) { return PlaylistAll, nil })
	if err != nil || !slices.Equal(result.Files, []string{"a.webm", "b.webm", "c.webm"}) {
		t.Fatal("bestaudio must preserve containers", result, err)
	}
}

func TestClassicDownloadWebMAudioCodecPrefixes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	tools := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
  *' --dump-json '*) printf '%s\n' '{"formats":[{"format_id":"251","ext":"webm","vcodec":"none","acodec":"vorbis.0"}]}' ;;
  *' --write-info-json '*) printf '1\t"clip.webm"\n' ;;
  *' -x --audio-format opus '*) printf 'audio' > clip.opus ;;
  *' -x --audio-format vorbis '*) printf 'audio' > clip.ogg ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	const link = "https://example.test/audio"
	for _, tc := range []struct{ name, table, filename string }{
		{"cached Opus", "251 webm  audio only │ opus.0 128k", "clip.opus"},
		{"probed Vorbis", "", "clip.ogg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Context{Folder: t.TempDir()}
			r := Runner{ToolsDir: tools, formatContext: c, formatURL: link, formatTable: tc.table}
			want := []string{tc.filename}
			result, err := r.ClassicDownloadConfirm(t.Context(), c, link, "251", false, nil)
			if err != nil || !slices.Equal(result.Files, want) || len(result.Existing) != 0 {
				t.Fatal(result, err)
			}
			result, err = r.ClassicDownloadConfirm(t.Context(), c, link, "251", false, nil)
			if err != nil || !slices.Equal(result.Existing, want) {
				t.Fatal(result, err)
			}
		})
	}
}

func TestClassicResume(t *testing.T) {
	if _, e := exec.LookPath("yt-dlp"); e != nil {
		t.Skip("requires yt-dlp")
	}
	data := bytes.Repeat([]byte("resume fixture "), 200000)
	var partialSize atomic.Int64
	var rangeSeen atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		if n := partialSize.Load(); n > 0 && q.Header.Get("Range") == fmt.Sprintf("bytes=%d-", n) {
			rangeSeen.Store(true)
		}
		http.ServeContent(slowWriter{w}, q, "resume.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	folder := t.TempDir()
	c := Context{Folder: folder}
	link := srv.URL + "/resume.mp4"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := Runner{OnProgress: func(s string) {
		var pct float64
		if _, err := fmt.Sscanf(s, "[download] %f%%", &pct); err == nil && pct > 10 {
			cancel()
		}
	}}
	_, e := r.ClassicDownloadConfirm(ctx, c, link, "", true, nil)
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	parts, e := filepath.Glob(filepath.Join(folder, "*.part"))
	if e != nil || len(parts) != 1 {
		t.Fatal(parts, e)
	}
	st, e := os.Stat(parts[0])
	if e != nil || st.Size() <= 0 || st.Size() >= int64(len(data)) {
		t.Fatal(st, e)
	}
	partialSize.Store(st.Size())
	r.OnProgress = nil
	result, e := r.ClassicDownloadConfirm(t.Context(), c, link, "", true, nil)
	if e != nil || len(result.Files) != 1 {
		t.Fatal(result, e)
	}
	saved, e := os.ReadFile(filepath.Join(folder, result.Files[0]))
	if e != nil || !bytes.Equal(saved, data) || !rangeSeen.Load() {
		t.Fatal("resume did not use the saved offset or produced a different file", e)
	}
	if _, e = os.Stat(parts[0]); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("stale partial", e)
	}
}

type slowWriter struct{ http.ResponseWriter }

func (w slowWriter) Write(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return w.ResponseWriter.Write(p)
}

func TestClassicProgressAndDiagnostics(t *testing.T) {
	var lines []string
	w := progressWriter{emit: func(s string) { lines = append(lines, s) }, duration: 100}
	w.Write([]byte("vidbutler-progress: 42.0%| 1.5MiB/s|00:12| 20.25MiB|NA\n" +
		"vidbutler-progress: 75.0%|NA|NA|NA| 2.85GiB\n" +
		"vidbutler-progress: 80.0%|NA|NA|NA|NA\n" +
		"out_time_us=50000000\nspeed=2x\nprogress=continue\n"))
	want := []string{"[download] 42.0% of 20.25MiB at 1.5MiB/s ETA 00:12", "[download] 75.0% of ~2.85GiB",
		"[download] 80.0%", "[ffmpeg] 50.0% of ~01:40 (00:50) at 2x ETA 00:25"}
	if !slices.Equal(lines, want) {
		t.Fatal(lines)
	}
	for raw, want := range map[string]string{
		"HTTP Error 404: url?token=private":                              "HTTP 404",
		"ERROR: could not find Safari cookies database at /private/file": "could not find Safari cookies database",
		"cookies: operation not permitted reading /private/file":         "browser cookies: permission denied",
		"Authorization: Bearer private":                                  "",
	} {
		if got := safeDiagnostic([]byte(raw)); got != want {
			t.Fatal(got)
		}
	}
}

func TestRefreshRollsBackIncompleteBatch(t *testing.T) {
	folder := t.TempDir()
	stage, e := os.MkdirTemp(folder, ".vidbutler-")
	if e != nil {
		t.Fatal(e)
	}
	names := []string{"a.jpg", "b.jpg", "new.jpg"}
	for _, name := range names {
		if name != "new.jpg" {
			if e = os.WriteFile(filepath.Join(folder, name), []byte("original"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if e = os.WriteFile(filepath.Join(stage, name), []byte("updated"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	entries, e := os.ReadDir(stage)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(stage, "b.jpg")); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(folder)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	_, e = publishOutputs(t.Context(), root, stage, entries, nil, func(string) bool { return true })
	if e == nil {
		t.Fatal("expected incomplete batch to fail")
	}
	for _, name := range names[:2] {
		b, e := root.ReadFile(name)
		if e != nil || string(b) != "original" {
			t.Fatal(name, string(b), e)
		}
	}
	if _, e = root.Lstat("new.jpg"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("partial output survived", e)
	}
}

func TestClassicJPEGXLPosterRefresh(t *testing.T) {
	testPosterRefresh(t, "jxl", []string{"ff0a001010505c080800010028004b188b15c249414e7f00", "ff0a001010505c080800010028004b188b15c249410efd01"})
}

func TestClassicICOPosterRefresh(t *testing.T) {
	testPosterRefresh(t, "ico", []string{
		"00000100010020200000010020007e0000001600000089504e470d0a1a0a0000000d4948445200000020000000200806000000737a7af400000009704859730000000100000001004f25c4d60000003049444154789cedce410d000008c4b023c1bf65082af87406d64a3279ac3fe7000000000000000000000000000000d7021510017d90c1a5860000000049454e44ae426082",
		"00000100010020200000010020007f0000001600000089504e470d0a1a0a0000000d4948445200000020000000200806000000737a7af400000009704859730000000100000001004f25c4d60000003149444154789cedcec10d003008c4b043eafe1b2350a7e0e32c10572793c3dee51c000000000000000000000000000000e0b704a3027a7b6432f00000000049454e44ae426082",
	})
}

func testPosterRefresh(t *testing.T, ext string, posters []string) {
	t.Helper()
	if _, err := exec.LookPath("yt-dlp"); err != nil {
		t.Skip("requires yt-dlp")
	}
	site := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(site, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	poster := "poster." + ext
	write("video.html", []byte(`<title>Test poster</title><video src="/video.mp4" poster="/`+poster+`"></video>`))
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	folder := t.TempDir()
	r := Runner{}
	var first string
	for _, pixel := range posters {
		data, err := hex.DecodeString(pixel)
		if err != nil {
			t.Fatal(err)
		}
		write(poster, data)
		files, err := r.ClassicThumbnailConfirm(t.Context(), Context{Folder: folder}, srv.URL+"/video.html", nil)
		if err != nil || len(files) != 1 || filepath.Ext(files[0]) != "."+ext {
			t.Fatal(files, err)
		}
		if first != "" && files[0] != first {
			t.Fatalf("poster path changed from %q to %q", first, files[0])
		}
		first = files[0]
		got, err := os.ReadFile(filepath.Join(folder, first))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("saved poster differs from served %s bytes: %v", ext, err)
		}
	}
}

func TestClassicOverwriteConfirmation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	downloadLog := filepath.Join(tools, "download.log")
	encodeLog := filepath.Join(tools, "encode.log")
	for tool, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --write-info-json '*) printf '{}\n' > 1.info.json; printf '1\t"Talk.mp4"\n'; exit 0 ;;
esac
: > ` + downloadLog + `
printf 'video' > Talk.mp4
printf 'WEBVTT\n' > Talk.zh-Hans.vtt
printf 'cover' > Talk.jpg`,
		"ffprobe": `printf '{"streams":[{"width":640,"height":480}],"format":{"duration":"1"}}'`,
		"ffmpeg": `case " $* " in
  *' -filters '*) printf 'Filters:\n .. subtitles V->V Render text subtitles\n'; exit 0 ;;
esac
: > ` + encodeLog + `
for out do :; done
printf 'encoded' > "$out"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := Runner{ToolsDir: tools}

	t.Run("hardsub prompts before downloading or encoding when output exists", func(t *testing.T) {
		folder := t.TempDir()
		c := Context{Folder: folder}
		existing := filepath.Join(folder, "Talk_zh-Hans_H264_TOP.mp4")
		if err := os.WriteFile(existing, []byte("prior hardsub"), 0600); err != nil {
			t.Fatal(err)
		}
		var prompted []string
		_, err := r.ClassicHardsubConfirm(t.Context(), c, "https://example.test/video", "zh-Hans", "manual", "h264", "top", func(out string) (bool, error) {
			prompted = append(prompted, out)
			return false, nil
		})
		if !errors.Is(err, ErrReplaceCancelled) || !slices.Equal(prompted, []string{"Talk_zh-Hans_H264_TOP.mp4"}) {
			t.Fatalf("got err=%v prompted=%v", err, prompted)
		}
		if _, err := os.Stat(downloadLog); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("yt-dlp download ran despite declined replacement")
		}
		if _, err := os.Stat(encodeLog); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("ffmpeg ran despite declined replacement")
		}
		if got, err := os.ReadFile(existing); err != nil || string(got) != "prior hardsub" {
			t.Fatalf("existing file changed: %q %v", got, err)
		}

		res, err := r.ClassicHardsubConfirm(t.Context(), c, "https://example.test/video", "zh-Hans", "manual", "h264", "top", func(out string) (bool, error) {
			return true, nil
		})
		if err != nil || res.Output != "Talk_zh-Hans_H264_TOP.mp4" {
			t.Fatalf("approved replace failed: %+v, %v", res, err)
		}
		if got, err := os.ReadFile(existing); err != nil || string(got) != "encoded" {
			t.Fatalf("existing file was not replaced: %q %v", got, err)
		}
	})

	t.Run("hardsub does not prompt when output does not exist", func(t *testing.T) {
		folder := t.TempDir()
		called := false
		res, err := r.ClassicHardsubConfirm(t.Context(), Context{Folder: folder}, "https://example.test/video", "zh-Hans", "manual", "h264", "bottom", func(string) (bool, error) {
			called = true
			return false, nil
		})
		if err != nil || called || res.Output != "Talk_zh-Hans_H264.mp4" {
			t.Fatalf("called=%v res=%+v err=%v", called, res, err)
		}
	})

	t.Run("reencode prompts only when a non-MP4 collides with existing MP4", func(t *testing.T) {
		os.Remove(encodeLog)
		folder := t.TempDir()
		c := Context{Folder: folder}
		if err := os.WriteFile(filepath.Join(folder, "clip.mkv"), []byte("source"), 0600); err != nil {
			t.Fatal(err)
		}
		mp4 := filepath.Join(folder, "clip.mp4")
		if err := os.WriteFile(mp4, []byte("existing mp4"), 0600); err != nil {
			t.Fatal(err)
		}
		var prompted []string
		_, _, err := r.reencode(t.Context(), c, "clip.mkv", true, func(out string) (bool, error) {
			prompted = append(prompted, out)
			return false, nil
		})
		if !errors.Is(err, ErrReplaceCancelled) || !slices.Equal(prompted, []string{"clip.mp4"}) {
			t.Fatalf("got err=%v prompted=%v", err, prompted)
		}
		if _, err := os.Stat(encodeLog); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("ffmpeg ran despite declined replacement")
		}
		if got, err := os.ReadFile(mp4); err != nil || string(got) != "existing mp4" {
			t.Fatalf("existing mp4 changed: %q %v", got, err)
		}

		out, _, err := r.reencode(t.Context(), c, "clip.mkv", true, func(string) (bool, error) {
			return true, nil
		})
		if err != nil || out != "clip.mp4" {
			t.Fatalf("approved reencode failed: %q %v", out, err)
		}
		if got, err := os.ReadFile(mp4); err != nil || string(got) != "encoded" {
			t.Fatalf("existing mp4 was not replaced: %q %v", got, err)
		}

		mp4Called := false
		out, _, err = r.reencode(t.Context(), c, "clip.mp4", true, func(string) (bool, error) {
			mp4Called = true
			return false, nil
		})
		if err != nil || mp4Called || out != "clip.mp4" {
			t.Fatalf("in-place mp4 reencode prompted unexpectedly: called=%v out=%q err=%v", mp4Called, out, err)
		}
	})
}

func TestChannelInspection(t *testing.T) {
	for _, path := range []string{"/@creator", "/@creator/streams", "/channel/UCabc", "/user/creator/", "/c/creator"} {
		if !isYouTubePlaylistPreflightURL("https://www.youtube.com" + path) {
			t.Errorf("missing inspection for %s", path)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	tools := t.TempDir()
	const script = `#!/bin/sh
case " $* " in
 *' --flat-playlist '*'/@nested '*) echo '{"_type":"playlist","entries":[{"_type":"playlist","entries":[]}]}' ;;
 *' --flat-playlist '*'/@tabs '*) echo '{"_type":"playlist","entries":[{"_type":"url","ie_key":"YoutubeTab","url":"https://www.youtube.com/@tabs/videos"}]}' ;;
 *' --flat-playlist '*) echo '{"_type":"playlist","entries":[{"title":"First"},{"title":"Second"}]}' ;;
 *) exit 1 ;;
esac`
	if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := Runner{ToolsDir: tools}
	c := Context{Folder: t.TempDir()}
	for _, name := range []string{"nested", "tabs"} {
		if p, _, err := r.InspectSource(t.Context(), c, "https://www.youtube.com/@"+name, "download"); p != nil || !strings.Contains(Diagnostic(err), "nested") {
			t.Errorf("%s: %v %v", name, p, err)
		}
	}
	o := DownloadOptions{URL: "https://www.youtube.com/@creator", PlaylistItems: []int{2}}
	_, err := r.DownloadConfirm(t.Context(), c, "download_video", o, func(p PlaylistPrompt) (PlaylistChoice, error) {
		if !slices.Equal(p.Selected, []int{2}) || len(p.Entries) != 2 {
			t.Fatal(p)
		}
		return PlaylistCancel, nil
	})
	if !errors.Is(err, ErrPlaylistCancelled) {
		t.Fatal(err)
	}
}

func TestClassicPlaylistHandling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}

	t.Run("mixed video and list URLs stay single-video without preflight", func(t *testing.T) {
		for rawURL, wantPreflight := range map[string]bool{
			"https://www.youtube.com/watch?v=8ZP5eqm4JqM&list=RD8ZP5eqm4JqM": false,
			"https://youtu.be/8ZP5eqm4JqM?list=PL123":                        false,
			"https://www.youtube.com/shorts/abc123?list=PL123":               false,
			"https://www.youtube.com/playlist?list=PL123":                    true,
			"https://music.youtube.com/playlist?list=OLAK123":                true,
			"https://www.youtube.com/@creator/videos":                        true,
			"https://www.youtube.com/@creator/shorts":                        true,
		} {
			if got := isYouTubePlaylistPreflightURL(rawURL); got != wantPreflight {
				t.Fatalf("isYouTubePlaylistPreflightURL(%q) = %v, want %v", rawURL, got, wantPreflight)
			}
		}

		tools := t.TempDir()
		argsLog := filepath.Join(tools, "yt-dlp.args")
		writeTool := `#!/bin/sh
printf '%s\n' "$*" >> ` + argsLog + `
case " $* " in
  *' --flat-playlist '*) exit 99 ;;
  *' --list-formats '*) printf '[info] Available formats for 8ZP5eqm4JqM:\nID EXT RESOLUTION\n18 mp4 640x360\n'; exit 0 ;;
  *' --write-info-json '*) printf '{}\n' > 1.info.json; printf '1\t"Single [8ZP5eqm4JqM].mp4"\n'; exit 0 ;;
  *' --load-info-json '*)
    printf 'video' > 'Single [8ZP5eqm4JqM].mp4'
    printf 'cover' > 'Single [8ZP5eqm4JqM].jpg'
    exit 0 ;;
  *' --write-thumbnail '*) printf 'thumb' > 'Single [8ZP5eqm4JqM].jpg'; exit 0 ;;
esac
exit 1
`
		if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(writeTool), 0700); err != nil {
			t.Fatal(err)
		}
		r := Runner{ToolsDir: tools}
		folder := t.TempDir()
		c := Context{Folder: folder}
		mixedURL := "https://www.youtube.com/watch?v=8ZP5eqm4JqM&list=RD8ZP5eqm4JqM"
		prompted := false
		failIfPrompted := func(PlaylistPrompt) (PlaylistChoice, error) {
			prompted = true
			return PlaylistCancel, nil
		}

		table, err := r.FormatTableConfirm(t.Context(), c, mixedURL, failIfPrompted)
		if err != nil || !strings.Contains(table, "18 mp4") || prompted {
			t.Fatalf("FormatTableConfirm failed: table=%q err=%v prompted=%v", table, err, prompted)
		}
		thumbs, err := r.ClassicThumbnailConfirm(t.Context(), c, mixedURL, failIfPrompted)
		if err != nil || len(thumbs) != 1 || prompted {
			t.Fatalf("ClassicThumbnailConfirm failed: thumbs=%v err=%v prompted=%v", thumbs, err, prompted)
		}
		dl, err := r.ClassicDownloadConfirm(t.Context(), c, mixedURL, "", true, failIfPrompted)
		if err != nil || len(dl.ReencodeFiles) != 1 || prompted {
			t.Fatalf("ClassicDownloadConfirm failed: dl=%+v err=%v prompted=%v", dl, err, prompted)
		}
		logged, err := os.ReadFile(argsLog)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
		if len(lines) != 4 {
			t.Fatalf("expected 4 yt-dlp calls (no preflight), got %d:\n%s", len(lines), string(logged))
		}
		for _, line := range lines {
			if !strings.Contains(line, " --no-playlist ") {
				t.Fatalf("missing --no-playlist in call: %s", line)
			}
		}
	})

	t.Run("playlist confirmation controls YouTube and generic playlists", func(t *testing.T) {
		tools := t.TempDir()
		workLog := filepath.Join(tools, "work.log")
		script := `#!/bin/sh
case " $* " in
  *' --flat-playlist '*)
    printf '%s\n' '{"_type":"playlist","title":"Two Track List","playlist_count":2,"entries":[{"title":"One","live_status":"is_upcoming"},{"title":"Two","duration":75.4,"live_status":"was_live"}]}'
    exit 0 ;;
  *' --list-formats '*)
    printf 'formats\n' >> ` + workLog + `
    case " $* " in
      *' --playlist-items 1 '*)
        printf '[info] Available formats for one:\nID EXT\n18 mp4\n' ;;
      *)
        printf '[info] Available formats for one:\nID EXT\n18 mp4\n\n[info] Available formats for two:\nID EXT\n22 mp4\n' ;;
    esac
    exit 0 ;;
  *' --write-info-json '*)
    printf 'plan\n' >> ` + workLog + `
    case " $* " in
      *' --playlist-items 2 '*)
        printf '{}\n' > 2.info.json
        printf '2\t"Two.mkv"\n' ;;
      *' --playlist-items 1 '*)
        printf '{}\n' > 1.info.json
        printf '1\t"One.mkv"\n' ;;
      *)
        printf '{}\n' > 1.info.json
        printf '{}\n' > 2.info.json
        printf '1\t"One.mkv"\n2\t"Two.mkv"\n' ;;
    esac
    exit 0 ;;
  *' --load-info-json '*)
    printf 'transfer\n' >> ` + workLog + `
    case " $* " in
      *'1.info.json'*)
        printf 'v1' > One.mkv
        printf 't1' > One.jpg ;;
      *'2.info.json'*)
        printf 'v2' > Two.mkv
        printf 't2' > Two.jpg ;;
    esac
    exit 0 ;;
  *' --write-thumbnail '*)
    printf 'thumb\n' >> ` + workLog + `
    case " $* " in
      *' --playlist-items 1 '*)
        printf 't1' > One.jpg ;;
      *)
        printf 't1' > One.jpg
        printf 't2' > Two.jpg ;;
    esac
    exit 0 ;;
esac
exit 1
`
		if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		r := Runner{ToolsDir: tools}
		ytPlaylist := "https://www.youtube.com/playlist?list=PLtwo"

		// Cancel during YouTube preflight stops before listing formats, planning downloads, or writing thumbnails.
		var seen []PlaylistPrompt
		cancelPrompt := func(p PlaylistPrompt) (PlaylistChoice, error) {
			seen = append(seen, p)
			return PlaylistCancel, nil
		}
		folder := t.TempDir()
		c := Context{Folder: folder}
		if _, err := r.FormatTableConfirm(t.Context(), c, ytPlaylist, cancelPrompt); !errors.Is(err, ErrPlaylistCancelled) {
			t.Fatalf("FormatTableConfirm cancel err = %v", err)
		}
		if _, err := r.ClassicThumbnailConfirm(t.Context(), c, ytPlaylist, cancelPrompt); !errors.Is(err, ErrPlaylistCancelled) {
			t.Fatalf("ClassicThumbnailConfirm cancel err = %v", err)
		}
		if _, err := r.ClassicDownloadConfirm(t.Context(), c, ytPlaylist, "", true, cancelPrompt); !errors.Is(err, ErrPlaylistCancelled) {
			t.Fatalf("ClassicDownloadConfirm cancel err = %v", err)
		}
		if len(seen) != 3 || seen[0].Count != 2 || !seen[0].KnownTotal || seen[0].Title != "Two Track List" {
			t.Fatalf("unexpected preflight prompts: %+v", seen)
		}
		if entries := seen[0].Entries; len(entries) != 2 || !entries[0].Upcoming || entries[0].Duration != "" || entries[1].Upcoming {
			t.Fatalf("unexpected playlist live status: %+v", entries)
		}
		if _, err := os.Stat(workLog); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("yt-dlp executed playlist work despite preflight cancellation")
		}

		// First-only selects item 1 cleanly on both YouTube and non-YouTube multi-entry URLs.
		firstOnly := func(PlaylistPrompt) (PlaylistChoice, error) { return PlaylistFirst, nil }
		table, err := r.FormatTableConfirm(t.Context(), c, ytPlaylist, firstOnly)
		if err != nil || strings.Count(table, "[info] Available formats for ") != 1 {
			t.Fatalf("first-only FormatTable = %q, %v", table, err)
		}
		firstFolder := t.TempDir()
		thumbs, err := r.ClassicThumbnailConfirm(t.Context(), Context{Folder: firstFolder}, "https://example.test/album", firstOnly)
		if err != nil || !slices.Equal(thumbs, []string{"One.jpg"}) {
			t.Fatalf("first-only non-YT thumbnails = %v, %v", thumbs, err)
		}
		dlFirst, err := r.ClassicDownloadConfirm(t.Context(), Context{Folder: t.TempDir()}, "https://example.test/album", "", true, firstOnly)
		if err != nil || !slices.Equal(dlFirst.ReencodeFiles, []string{"One.mkv"}) {
			t.Fatalf("first-only non-YT download = %+v, %v", dlFirst, err)
		}

		for _, link := range []string{ytPlaylist, "https://example.test/playlist"} {
			selected, err := r.ClassicDownloadConfirm(t.Context(), Context{Folder: t.TempDir()}, link, "", true, func(p PlaylistPrompt) (PlaylistChoice, error) {
				if len(p.Entries) != 2 || p.Entries[1].Index != 2 || !strings.HasPrefix(p.Entries[1].Title, "Two") || p.Entries[1].Duration != "01:15" {
					t.Fatal(p)
				}
				return "[2]", nil
			})
			if err != nil || !slices.Equal(selected.ReencodeFiles, []string{"Two.mkv"}) || slices.Contains(selected.Files, "One.jpg") {
				t.Fatal(link, selected, err)
			}
		}

		// Approve-all downloads every entry and collects all media items for batch re-encoding.
		allFolder := t.TempDir()
		dlAll, err := r.ClassicDownloadConfirm(t.Context(), Context{Folder: allFolder}, ytPlaylist, "", true, func(PlaylistPrompt) (PlaylistChoice, error) {
			return PlaylistAll, nil
		})
		if err != nil || !slices.Equal(dlAll.ReencodeFiles, []string{"One.mkv", "Two.mkv"}) {
			t.Fatalf("all-items download = %+v, %v", dlAll, err)
		}
	})

	t.Run("batch reencode processes all items and stops cleanly on declined overwrite", func(t *testing.T) {
		tools := t.TempDir()
		for tool, script := range map[string]string{
			"ffprobe": `printf '{"streams":[{"width":640,"height":480}],"format":{"duration":"1"}}'`,
			"ffmpeg": `for out do :; done
printf 'encoded:%s' "$(basename "$out")" > "$out"`,
		} {
			if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		folder := t.TempDir()
		for _, name := range []string{"One.mkv", "Two.mkv", "Two.mp4", "Three.webm", "One.jpg"} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte("orig:"+name), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var progress []string
		r := Runner{ToolsDir: tools, OnProgress: func(msg string) { progress = append(progress, msg) }}
		var confirmFiles []string
		completed, err := r.ClassicReencodeBatchConfirm(t.Context(), Context{Folder: folder}, []string{"One.mkv", "Two.mkv", "Three.webm", "One.mkv"}, func(out string) (bool, error) {
			confirmFiles = append(confirmFiles, out)
			return false, nil
		})
		if !errors.Is(err, ErrReplaceCancelled) || len(completed) != 1 || completed[0].Output != "One.mp4" {
			t.Fatalf("declined batch item 2 = completed:%+v err:%v", completed, err)
		}
		if !slices.Equal(confirmFiles, []string{"Two.mp4"}) {
			t.Fatalf("unexpected replace confirmations: %v", confirmFiles)
		}
		if got, _ := os.ReadFile(filepath.Join(folder, "Two.mp4")); string(got) != "orig:Two.mp4" {
			t.Fatalf("Two.mp4 was modified after decline: %q", got)
		}

		progress = nil
		completed, err = r.ClassicReencodeBatchConfirm(t.Context(), Context{Folder: folder}, []string{"One.mp4", "Two.mkv", "Three.webm"}, func(string) (bool, error) {
			return true, nil
		})
		if err != nil || len(completed) != 3 {
			t.Fatalf("approved batch reencode = %+v, %v", completed, err)
		}
		for _, want := range []string{"One.mp4", "Two.mp4", "Three.mp4"} {
			got, readErr := os.ReadFile(filepath.Join(folder, want))
			if readErr != nil || string(got) != "encoded:"+want {
				t.Fatalf("output %s = %q, %v", want, got, readErr)
			}
		}
		if !slices.Contains(progress, "reencodingItem\t2\t3\tTwo.mkv") || !slices.Contains(progress, "reencodingItem\t3\t3\tThree.webm") {
			t.Fatalf("missing batch item progress events: %v", progress)
		}
	})
}

func TestPlaylistSubset(t *testing.T) {
	p := PlaylistPrompt{Count: 120, Entries: []PlaylistEntry{{Index: 1}, {Index: 3}, {Index: 4}}}
	for _, choice := range []PlaylistChoice{"[]", "null", "[0]", "[3,3]", "[2]", "[120]", "[1.2]", "--all", "[4,1]"} {
		items, confirmed, err := confirmPlaylistAction(func(PlaylistPrompt) (PlaylistChoice, error) { return choice, nil }, p)
		if choice == "[4,1]" {
			if err != nil || !confirmed || !slices.Equal(playlistArgs(nil, items), []string{"--playlist-items", "1,4"}) {
				t.Fatal(items, confirmed, err)
			}
		} else if err == nil || confirmed {
			t.Fatal(choice, items)
		}
	}
}

func TestTransferProgressMetadata(t *testing.T) {
	var lines []string
	w := progressWriter{emit: func(s string) { lines = append(lines, s) }}
	title := strings.Repeat("音楽", 60) + " | Part 2\nextra"
	raw, _ := json.Marshal(title)
	item := "|2|3|9|" + string(raw) + "\n"
	w.Write([]byte("vidbutler-progress: 32.5%|2MiB/s|00:10|20MiB|NA|6.5MiB" + item +
		"vidbutler-process:started|Merger" + item +
		"vidbutler-process:finished|Merger" + item +
		"vidbutler-progress:NA|2MiB/s|NA|NA|NA|7MiB" + item))
	want := []string{"[download] 32.5% of 20MiB at 2MiB/s ETA 00:10", "[merging]", "[download] at 2MiB/s"}
	if len(lines) != len(want) {
		t.Fatal(lines)
	}
	for i, line := range lines {
		status, data, _ := strings.Cut(line, "\t")
		var info transferInfo
		if status != want[i] || json.Unmarshal([]byte(data), &info) != nil || info.Title != title || info.Index != 9 || info.Current != 2 || info.Total != 3 || info.Downloaded != []string{"6.5MiB", "", "7MiB"}[i] {
			t.Fatal(line)
		}
	}
}

func TestPlaylistSourceWithVideoID(t *testing.T) {
	p := ConfirmedPlaylist{source: "https://www.youtube.com/watch?v=two&list=PLtracks", Items: []int{1}, entries: []PlaylistEntry{{Index: 2, videoID: "two"}}}
	if index, known := p.Match(p.source); !known || index != 2 {
		t.Fatalf("expected excluded video 2, got index=%d known=%t", index, known)
	}
}

func TestConfirmedPlaylistCovers(t *testing.T) {
	p := ConfirmedPlaylist{source: "https://www.youtube.com/playlist?list=PLtracks", Items: []int{1}, entries: []PlaylistEntry{{Index: 1, videoID: "one"}, {Index: 2, videoID: "two"}}}
	for link, want := range map[string]bool{
		p.source: true,
		"https://music.youtube.com/playlist?list=PLtracks&feature=share": true,
		"https://www.youtube.com/watch?v=one":                            true,
		"https://youtu.be/two?t=20":                                      true,
		"https://www.youtube.com/shorts/two":                             true,
		"https://www.youtube.com/watch?v=other":                          false,
		"https://www.youtube.com/playlist?list=PLother":                  false,
		"https://example.test/watch?v=one&list=PLtracks":                 false,
	} {
		if got := p.Covers(link); got != want {
			t.Errorf("Covers(%q) = %v, want %v", link, got, want)
		}
	}
}
