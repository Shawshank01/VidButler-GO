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

func TestDownloadValidation(t *testing.T) {
	c := Context{}
	u := "https://example.test/video"
	for _, o := range []DownloadOptions{{URL: "file:///etc/hosts"}, {URL: u, FormatCode: "--exec"}, {URL: u, Container: "../file"}, {URL: u, MaxHeight: -1}, {URL: u, ExactHeight: true}, {URL: u, ExactHeight: true, Height: 720, MaxHeight: 480}, {URL: u, Compatible: true, Container: "mkv"}} {
		if _, e := o.flags("download_video", c); e == nil {
			t.Fatal(o)
		}
	}
	if runtime.GOOS != "windows" {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte("#!/bin/sh\necho 'ERROR: Requested format is not available' >&2\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		r := Runner{ToolsDir: bin}
		for _, exact := range []bool{false, true} {
			_, err := r.fetch(t.Context(), Context{Folder: t.TempDir()}, "download_video", DownloadOptions{URL: u, Height: 720, ExactHeight: exact}, nil)
			want := "No matching format at or below 720p."
			if exact {
				want = "No matching format at exactly 720p."
			}
			if Diagnostic(err) != want {
				t.Errorf("got %q, want %q", Diagnostic(err), want)
			}
		}
	}
	if _, e := (DownloadOptions{URL: u, Lang: "en,all"}).subtitleArgs(c, "manual"); e == nil {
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
	if _, e = clip.flags("download_section", Context{Proxy: "socks5://localhost:1234"}); Diagnostic(e) != "Clipping is unavailable with a SOCKS proxy. Disable the proxy or use an HTTP proxy." {
		t.Fatal("expected SOCKS clip diagnostic", e)
	}
	clip.Playlist = true
	if _, e = clip.flags("download_section", c); Diagnostic(e) != "Clipping is only available for a single video or audio source." {
		t.Fatal("expected playlist clip diagnostic", e)
	}
	clip.Playlist = false
	clip.End = "0:02"
	if _, e = clip.flags("download_section", c); e == nil {
		t.Fatal("reversed range accepted")
	}
}

func TestDownloadEmptyOutputDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	tools := t.TempDir()
	const script = `#!/bin/sh
case "$*" in
  */empty-file) : > output ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := Runner{ToolsDir: tools}
	for _, tt := range []struct {
		kind, want string
		options    DownloadOptions
	}{
		{"download_section", "No clip was saved. Check that both timestamps are within the source duration.",
			DownloadOptions{MediaType: "video", Container: "webm", Start: "1", End: "2"}},
		{"download_thumbnail", "yt-dlp reported no saved thumbnail file.", DownloadOptions{}},
	} {
		for _, path := range []string{"no-file", "empty-file"} {
			t.Run(tt.kind+"/"+path, func(t *testing.T) {
				options := tt.options
				options.URL = "https://example.test/" + path
				result, err := r.DownloadConfirm(t.Context(), Context{Folder: t.TempDir()}, tt.kind, options, nil)
				if len(result.Files) != 0 || !errors.Is(err, errNoOutput) || Diagnostic(err) != tt.want {
					t.Fatalf("got files %v and error %v, want %q", result.Files, err, tt.want)
				}
			})
		}
	}
}

func TestPlaylistVariantNames(t *testing.T) {
	seen := map[string]bool{}
	for _, o := range []DownloadOptions{{Height: 720}, {Height: 1080}, {MaxHeight: 720}, {Compatible: true}, {FormatCode: "137+140"}, {FormatCode: "136+140"}} {
		o.URL = "https://example.com/playlist"
		o.Playlist = true
		args, err := o.flags("download_video", Context{})
		i := slices.Index(args, "-o")
		if err != nil || i < 0 || seen[args[i+1]] {
			t.Errorf("missing or ambiguous variant name: %v %v", args, err)
			continue
		}
		seen[args[i+1]] = true
	}
}

func TestDownloadOutputFlags(t *testing.T) {
	const title = "%(title).140B [%(id).40B]"
	const mp4Sort = "res,vcodec:h264,ext:mp4:m4a"
	for _, tc := range []struct {
		name, tool string
		options    DownloadOptions
		include    []string
		exclude    []string
	}{
		{"default video", "download_video", DownloadOptions{}, []string{"--format-sort", mp4Sort, "--remux-video"}, []string{"-o"}},
		{"compatible video", "download_video", DownloadOptions{Compatible: true}, []string{"--format-sort", mp4Sort}, []string{"-o"}},
		{"preferred height", "download_video", DownloadOptions{Height: 720}, []string{"-o", title + " [%(height)sp].%(ext)s", "bv*[height=720]+ba/b[height=720]/bv*[height<=720]+ba/b[height<=720]", mp4Sort}, nil},
		{"strict height", "download_video", DownloadOptions{Height: 720, ExactHeight: true, Container: "mp4"}, []string{"bv*[height=720]+ba/b[height=720]"}, nil},
		{"height cap", "download_video", DownloadOptions{MaxHeight: 1080}, []string{"bv*[height<=1080]+ba/b[height<=1080]", mp4Sort, "-o"}, nil},
		{"height and cap", "download_video", DownloadOptions{Height: 720, MaxHeight: 1080}, []string{"bv*[height=720]+ba/b[height=720]/bv*[height<=720]+ba/b[height<=720]"}, nil},
		{"compatible fallback", "download_video", DownloadOptions{Height: 720, Compatible: true}, []string{"bv[vcodec^=avc][height=720]+ba[acodec^=mp4a]/b[vcodec^=avc][acodec^=mp4a][height=720]/bv[vcodec^=avc][height<=720]+ba[acodec^=mp4a]/b[vcodec^=avc][acodec^=mp4a][height<=720]"}, nil},
		{"explicit streams", "download_video", DownloadOptions{FormatCode: "137+140"}, []string{"137+140"}, nil},
		{"MP4 clip fallback", "download_section", DownloadOptions{MediaType: "video", Height: 1080, Start: "1", End: "2"},
			[]string{"bv*[height=1080]+ba/b[height=1080]/bv*[height<=1080]+ba/b[height<=1080]", title + " [clip 1-2 video mp4 %(height)sp].%(ext)s"}, nil},
		{"MP3 cover", "download_audio", DownloadOptions{Format: "mp3"}, []string{"--convert-thumbnails", "jpg", "--embed-thumbnail"}, []string{"-o"}},
		{"M4A cover", "download_audio", DownloadOptions{Format: "m4a"}, []string{"--convert-thumbnails", "jpg", "--embed-thumbnail"}, []string{"-o"}},
		{"best audio", "download_audio", DownloadOptions{}, nil, []string{"--embed-thumbnail", "-o"}},
		{"WebM clip", "download_section", DownloadOptions{MediaType: "video", Container: "webm", MaxHeight: 720, Start: "1", End: "2"},
			[]string{"--recode-video", "--no-overwrites", title + " [clip 1-2 video webm 720p-max %(height)sp].%(ext)s"}, []string{"--remux-video", "--embed-thumbnail"}},
		{"MP4 clip", "download_section", DownloadOptions{MediaType: "video", Start: "1", End: "2"},
			[]string{"--remux-video", mp4Sort, title + " [clip 1-2 video mp4].%(ext)s"}, []string{"--embed-thumbnail"}},
		{"M4A clip", "download_section", DownloadOptions{MediaType: "audio", Format: "m4a", Start: "1", End: "2"},
			[]string{title + " [clip 1-2 audio m4a].%(ext)s"}, []string{"--embed-thumbnail"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.options.URL = "https://example.test/video"
			args, err := tc.options.flags(tc.tool, Context{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.tool == "download_video" && tc.options.Container == "" && !tc.options.Compatible && (tc.options.Height > 0 || tc.options.MaxHeight > 0) {
				if !slices.Contains(args, "mp4/mkv") || slices.Contains(args, "--remux-video") {
					t.Errorf("expected flexible merge: %v", args)
				}
			} else if tc.tool == "download_video" || tc.options.MediaType == "video" && tc.options.Container == "" {
				for _, flag := range []string{"--merge-output-format", "--remux-video"} {
					i := slices.Index(args, flag)
					if i < 0 || i+1 >= len(args) || args[i+1] != "mp4" {
						t.Errorf("expected %s mp4 in %v", flag, args)
					}
				}
			}
			for _, flag := range tc.include {
				if !slices.Contains(args, flag) {
					t.Errorf("missing %q in %v", flag, args)
				}
			}
			for _, flag := range append(tc.exclude, "--restrict-filenames") {
				if slices.Contains(args, flag) {
					t.Errorf("unexpected %q in %v", flag, args)
				}
			}
		})
	}
}

func TestInvalidLanguageIsRejectedBeforeLookingUpSubtitles(t *testing.T) {
	r := Runner{ToolsDir: "relative-tools-dir"}
	c := Context{}
	const link, lang = "https://example.test/video", "en,all"
	_, download := r.fetch(t.Context(), c, "download_subtitles", DownloadOptions{URL: link, Lang: lang}, nil)
	_, hardsub := r.hardsubTrack(t.Context(), c, link, lang, "", "", nil)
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
	_, e := new(Runner).stageOutputs(ctx, Context{Folder: folder}, func(dir string) error { cancel(); return os.WriteFile(filepath.Join(dir, "fixture"), nil, 0600) }, nil, nil)
	files, _ := os.ReadDir(folder)
	if e == nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}
func TestCaptionsAndProgress(t *testing.T) {
	s := string(parseCaptionTranscript("WEBVTT\n\n00:00.000 --> 00:01.000\n<b>hello</b> &amp; goodbye\n", false).Text)
	if s != "[00:00.000–00:01.000] hello & goodbye\n" {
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
	pages := transcript.Pages(59)
	want := []CaptionPage{
		{From: "00:01.000", Through: "00:02.900", Text: "[00:01.000–00:01.900] one\n[00:02.000–00:02.900] second cue\n"},
		{From: "00:03.000", Through: "00:03.900", Text: "[00:03.000–00:03.900] Hi\n", cue: 2},
	}
	if !slices.Equal(pages, want) {
		t.Fatal(pages)
	}
	transcript = parseCaptionTranscript("WEBVTT\n\n00:04.000 --> 00:05.000\n🙂🙂🙂🙂🙂🙂🙂🙂 café\n", false)
	want = []CaptionPage{
		{From: "00:04.000", Through: "00:05.000", Text: "[00:04.000–00:05.000] 🙂🙂🙂🙂🙂🙂🙂\n"},
		{From: "00:04.000", Through: "00:05.000", Text: "[00:04.000–00:05.000] 🙂 café\n", offset: 7},
	}
	if pages := transcript.Pages(30); !slices.Equal(pages, want) {
		t.Fatal(pages)
	}
	if pages := transcript.PagesFrom(want[1], 40); !slices.Equal(pages, want[1:]) {
		t.Fatal(pages)
	}
}

func TestCaptionPageThroughIncludesOverlappingCues(t *testing.T) {
	transcript := parseCaptionTranscript("WEBVTT\n\n00:01.000 --> 00:00:10.000\nLong cue\n\n00:04.000 --> 00:06.000\nShort cue\n", false)
	pages := transcript.Pages(100)
	if len(pages) != 1 || pages[0].From != "00:01.000" || pages[0].Through != "00:00:10.000" {
		t.Fatal(pages)
	}
	if from, through := transcript.Times(0, len(transcript.Text)); from != "00:01.000" || through != "00:00:10.000" {
		t.Fatal(from, through)
	}
	pages = transcript.Pages(40)
	if len(pages) != 2 || pages[0].Through != "00:00:10.000" || pages[1].Through != "00:06.000" {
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
	if got := string(parseCaptionTranscript(input, true).Text); got != "[00:01.000–00:02.000] first second\n[00:03.000–00:04.000] third\n[00:09.000–00:10.000] second third\n" {
		t.Fatal(got)
	}
	if got := string(parseCaptionTranscript(input, false).Text); got != "[00:01.000–00:02.000] first second\n[00:02.000–00:03.000] first second\n[00:03.000–00:04.000] second third\n[00:09.000–00:10.000] second third\n" {
		t.Fatal(got)
	}
}

func TestSubtitleSelectionArgs(t *testing.T) {
	o := DownloadOptions{URL: "https://example.test/video", Lang: "zh-Hans"}
	for _, tc := range []struct {
		kind, flag, other string
		playlist          bool
	}{
		{"manual", "--write-subs", "--write-auto-subs", false},
		{"auto-original", "--write-auto-subs", "--write-subs", true},
	} {
		o.Playlist = tc.playlist
		args, err := o.subtitleArgs(Context{}, tc.kind)
		if err != nil || slices.Contains(args, tc.other) || !slices.Contains(args, tc.flag) || !slices.Contains(args, "^zh-Hans$") ||
			slices.Contains(args, "--yes-playlist") != tc.playlist || slices.Contains(args, "--playlist-items") == tc.playlist {
			t.Fatalf("%s: %v, %v", tc.kind, args, err)
		}
	}
	if _, err := o.subtitleArgs(Context{}, "unknown"); err == nil {
		t.Fatal("accepted unknown track type")
	}
}

func TestAACEncoderArgs(t *testing.T) {
	for _, encoder := range []string{"aac", "libfdk_aac", "aac_at"} {
		want := []string{"-c:a", encoder, "-b:a", "128k"}
		if encoder == "aac_at" {
			want = append(want, "-aac_at_mode", "cvbr")
		}
		if got := appendAACArgs(nil, encoder); !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
}

func TestStageAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := new(Runner).stageOutputs(ctx, Context{Folder: t.TempDir()}, func(string) error {
		t.Fatal("started canceled operation")
		return nil
	}, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
