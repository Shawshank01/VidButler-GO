package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestNeedsDownloadFolder(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name  string
		prefs settings.Preferences
		want  bool
	}{
		{"new profile", settings.Preferences{}, true},
		{"dismissed", settings.Preferences{FolderPrompted: true}, false},
		{"existing folder", settings.Preferences{Folder: dir}, false},
		{"missing folder", settings.Preferences{Folder: filepath.Join(dir, "missing"), FolderPrompted: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsDownloadFolder(tc.prefs); got != tc.want {
				t.Fatalf("needsDownloadFolder = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInitialFolderCreationFallsBackToPicker(t *testing.T) {
	for _, choice := range []string{"choose", "dismiss"} {
		t.Run(choice, func(t *testing.T) {
			dir := t.TempDir()
			defaultFolder := filepath.Join(dir, "Downloads")
			if err := os.WriteFile(defaultFolder, nil, 0600); err != nil {
				t.Fatal(err)
			}
			profile := filepath.Join(dir, "profile")
			d := Desktop{profile: profile, core: backend.New(profile, "")}
			want := ""
			if choice == "choose" {
				want = t.TempDir()
			}
			picked := false
			folder, err := d.setInitialDownloadFolder(t.Context(), defaultFolder, "create", func(createErr error) (string, error) {
				picked = true
				if createErr == nil {
					t.Fatal("picker did not receive the default folder error")
				}
				return want, nil
			})
			if err != nil || !picked || folder != want {
				t.Fatal(folder, picked, err)
			}
			p, err := d.core.Preferences.Read()
			if err != nil || !p.FolderPrompted || p.Folder != want || needsDownloadFolder(p) {
				t.Fatal(p, err)
			}
		})
	}
}

func TestClassicCookieAccessFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	for _, tc := range []struct{ diagnostic, browser string }{
		{"could not copy the cookie database: Permission denied", "Chrome"},
		{"could not find Chrome cookies database", "Chrome"},
		{"unable to open video titled cookies: permission denied", ""},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\necho 'ERROR: " + tc.diagnostic + "' >&2\nexit 1\n"
			if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			d := Desktop{core: backend.New(t.TempDir(), bin)}
			if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
				p.Browser = "chrome"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(t.Context(), application.WindowKey, queryTestWindow{id: 1})
			const link = "https://example.test/video"
			listing, err := d.ListSubtitles(ctx, link)
			if err != nil || !listing.Error || listing.Subtitles == nil || listing.CookieBrowser != tc.browser {
				t.Fatalf("subtitle listing = %+v, %v", listing, err)
			}
			result, err := d.Classic(ctx, ClassicRequest{Action: "formats", URL: link})
			if err != nil || result.Success || result.Cancelled || result.CookieBrowser != tc.browser {
				t.Fatalf("format listing = %+v, %v", result, err)
			}
		})
	}
}

func TestDependenciesKeepResolvedToolsWhenVersionFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	bin := t.TempDir()
	for tool, script := range map[string]string{
		"yt-dlp": "exit 1",
		"ffmpeg": `case " $* " in
  *' -version '*) exit 1 ;;
  *' -filters '*) printf ' ... subtitles V->V Render subtitles\n' ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := Desktop{core: backend.New(t.TempDir(), bin)}
	result := d.Dependencies(t.Context())
	deps := result.Dependencies
	if !result.AllInstalled || len(deps) != 2 || deps[1].HasSubtitlesFilter == nil || !*deps[1].HasSubtitlesFilter {
		t.Fatal(result)
	}
	for _, dep := range deps {
		if !dep.Installed || dep.Version != "Version unavailable" {
			t.Fatal(dep)
		}
	}
}

func TestAppendCleanupCandidate(t *testing.T) {
	dir := t.TempDir()
	pre := filepath.Join(dir, "pre.webm")
	fresh := filepath.Join(dir, "fresh.jpg")
	for _, path := range []string{pre, fresh} {
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	preInfo, err := os.Lstat(pre)
	if err != nil {
		t.Fatal(err)
	}
	reused := map[string]os.FileInfo{"pre.webm": preInfo}
	var tmp, existing []string
	appendCleanupCandidate(dir, reused, &tmp, &existing, "pre.webm", nil)
	appendCleanupCandidate(dir, reused, &tmp, &existing, "fresh.jpg", nil)
	appendCleanupCandidate(dir, reused, &tmp, &existing, "fresh.jpg", nil)
	if !slices.Equal(tmp, []string{"fresh.jpg"}) {
		t.Fatalf("tmp = %v, want [fresh.jpg]", tmp)
	}
	if !slices.Equal(existing, []string{"pre.webm"}) {
		t.Fatalf("existing = %v, want [pre.webm]", existing)
	}
}

func TestManagedDownloadFoldersAndClassicSanitization(t *testing.T) {
	parent := t.TempDir()
	profile := filepath.Join(parent, "profile")
	if err := os.MkdirAll(filepath.Join(profile, "tool-data"), 0700); err != nil {
		t.Fatal(err)
	}
	d := &Desktop{profile: profile, core: backend.New(profile, "")}
	for _, folder := range []string{profile, filepath.Join(profile, "tool-data", "new")} {
		if !errors.Is(d.validateDownloadFolder(folder), errManagedDownloadFolder) {
			t.Fatal("allowed a managed download folder", folder)
		}
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(profile, alias); err == nil && !errors.Is(d.validateDownloadFolder(filepath.Join(alias, "future")), errManagedDownloadFolder) {
		t.Fatal("allowed a managed download folder through a symlink")
	}
	downloads := filepath.Join(parent, "downloads")
	if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
		p.Folder = downloads
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []json.RawMessage{json.RawMessage(strconv.Quote(filepath.Join(parent, "other"))), json.RawMessage(`""`), json.RawMessage(`null`)} {
		if _, err := d.SaveClassic(map[string]json.RawMessage{"downloadFolder": raw}); err == nil {
			t.Fatalf("SaveClassic accepted a folder edit: %s", raw)
		}
	}
	changes := map[string]json.RawMessage{
		"downloadFolder": json.RawMessage(strconv.Quote(downloads)),
		"browser":        json.RawMessage(`"firefox"`), "proxyType": json.RawMessage(`123`),
		"aiProvider": json.RawMessage(`"ollama"`),
	}
	view, err := d.SaveClassic(changes)
	if err != nil || view.Browser != "firefox" || view.DownloadFolder != downloads ||
		view.ProxyType != "socks5" || view.SystemLanguage == "" {
		t.Fatal(view, err)
	}
}

type queryTestWindow struct {
	application.Window
	id uint
}

func (w queryTestWindow) ID() uint { return w.id }

func TestAIAndClassicQueriesCanOverlap(t *testing.T) {
	d := &Desktop{}
	window := queryTestWindow{id: 1}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	query, _, finishQuery, err := d.startTask(ctx, false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer finishQuery()
	chat, _, finishChat, err := d.begin(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	defer finishChat()
	if _, _, done, err := d.begin(ctx, false); err == nil {
		done()
		t.Fatal("mutating Classic task overlapped chat")
	}
	if !d.CancelClassicQuery(ctx) || query.Err() == nil || chat.Err() != nil {
		t.Fatal("cancelling the queued query affected the wrong task")
	}
}

func TestProviderUpdateMergesOnlySuppliedFields(t *testing.T) {
	model := " replacement "
	saved := settings.Config{Model: "original", BaseURL: "https://server.example.test/api"}
	merged := (ProviderUpdate{Type: "openai-compatible", Model: &model}).merge(saved)
	if merged.Model != "replacement" || merged.BaseURL != saved.BaseURL {
		t.Fatal(merged)
	}
	blank := ""
	if merged := (ProviderUpdate{Type: "openai-compatible", BaseURL: &blank}).merge(saved); merged.BaseURL != "" || merged.Model != saved.Model {
		t.Fatal(merged)
	}
	if merged := (ProviderUpdate{Type: "gemini", BaseURL: &model}).merge(settings.Config{Thinking: "high"}); merged.BaseURL != "" || merged.Thinking != "high" {
		t.Fatal(merged)
	}
	if settings.EffectiveConfig("gemini", settings.Config{}) != settings.EffectiveConfig("gemini", settings.Config{Thinking: "low"}) {
		t.Fatal("omitted thinking default differs from low")
	}
}

func TestClassicHardsubExcludesFinishedOutputFromCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	for tool, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --write-info-json '*) printf '{}\n' > 1.info.json; printf '1\t"Talk.mp4"\n'; exit 0 ;;
esac
printf 'video' > Talk.mp4
printf 'WEBVTT\n' > Talk.zh-Hans.vtt
printf 'cover' > Talk.jpg`,
		"ffprobe": `printf '{"streams":[{"width":640,"height":480}],"format":{"duration":"1"}}'`,
		"ffmpeg": `case " $* " in
  *' -filters '*) printf 'Filters:\n .. subtitles V->V Render text subtitles\n'; exit 0 ;;
esac
for out do :; done
printf 'encoded' > "$out"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	profile := t.TempDir()
	d := &Desktop{profile: profile, core: backend.New(profile, tools)}
	if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
		p.Folder = folder
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), application.WindowKey, queryTestWindow{id: 1})
	res, err := d.Classic(ctx, ClassicRequest{
		Action: "hardsub", URL: "https://example.test/video",
		Lang: "zh-Hans", SubtitleType: "manual", Codec: "h264", Position: "top",
	})
	if err != nil || !res.Success {
		t.Fatalf("Classic hardsub = %v, %v", res, err)
	}
	tmp := res.TmpFiles
	slices.Sort(tmp)
	wantTmp := []string{"Talk.jpg", "Talk.mp4", "Talk.zh-Hans.vtt"}
	if !slices.Equal(tmp, wantTmp) {
		t.Fatalf("tmpFiles = %v, want %v (finished MP4 must not be offered for cleanup)", tmp, wantTmp)
	}
	files := res.Files
	if !slices.Contains(files, "Talk_zh-Hans_H264_TOP.mp4") {
		t.Fatalf("missing finished output in %v", files)
	}
}

func TestClassicOverwriteConfirmationFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	for tool, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --write-info-json '*) printf '{}\n' > 1.info.json; printf '1\t"Talk.mp4"\n'; exit 0 ;;
esac
printf 'video' > Talk.mp4
printf 'WEBVTT\n' > Talk.zh-Hans.vtt
printf 'cover' > Talk.jpg`,
		"ffprobe": `printf '{"streams":[{"width":640,"height":480}],"format":{"duration":"1"}}'`,
		"ffmpeg": `case " $* " in
  *' -filters '*) printf 'Filters:\n .. subtitles V->V Render text subtitles\n'; exit 0 ;;
esac
for out do :; done
printf 'encoded' > "$out"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	profile := t.TempDir()
	d := &Desktop{profile: profile, core: backend.New(profile, tools)}
	if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
		p.Folder = folder
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "Talk_zh-Hans_H264_TOP.mp4"), []byte("prior hardsub"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "clip.mkv"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "clip.mp4"), []byte("prior mp4"), 0600); err != nil {
		t.Fatal(err)
	}

	runWithDecision := func(req ClassicRequest, allow bool) (ClassicResult, string, string) {
		var gotKind, gotFile string
		var ctx context.Context
		w := chatTestWindow{
			queryTestWindow: queryTestWindow{id: 1},
			onEvent: func(event *application.CustomEvent) {
				if event.Name != "classic-confirm" {
					return
				}
				data, _ := event.Data.(view)
				id, _ := data["requestId"].(string)
				gotKind, _ = data["kind"].(string)
				gotFile, _ = data["file"].(string)
				go d.Confirm(ctx, id, allow)
			},
		}
		ctx = context.WithValue(t.Context(), application.WindowKey, w)
		res, err := d.Classic(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res, gotKind, gotFile
	}

	hardsubReq := ClassicRequest{
		Action: "hardsub", URL: "https://example.test/video",
		Lang: "zh-Hans", SubtitleType: "manual", Codec: "h264", Position: "top",
	}
	res, kind, file := runWithDecision(hardsubReq, false)
	if !res.Cancelled || res.Success || kind != "hardsub" || file != "Talk_zh-Hans_H264_TOP.mp4" {
		t.Fatalf("declined hardsub = %v (%s, %s)", res, kind, file)
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "Talk_zh-Hans_H264_TOP.mp4")); string(got) != "prior hardsub" {
		t.Fatalf("hardsub overwritten despite cancel: %q", got)
	}

	res, kind, file = runWithDecision(hardsubReq, true)
	if !res.Success || res.Cancelled || kind != "hardsub" || file != "Talk_zh-Hans_H264_TOP.mp4" {
		t.Fatalf("approved hardsub = %v (%s, %s)", res, kind, file)
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "Talk_zh-Hans_H264_TOP.mp4")); string(got) != "encoded" {
		t.Fatalf("hardsub not replaced after approval: %q", got)
	}

	ctx := context.WithValue(t.Context(), application.WindowKey, queryTestWindow{id: 1})
	if _, err := d.Classic(ctx, ClassicRequest{Action: "reencode"}); err == nil {
		t.Fatal("empty re-encode request succeeded")
	}
	reencodeReq := ClassicRequest{Action: "reencode", Files: []string{"clip.mkv"}}
	res, kind, file = runWithDecision(reencodeReq, false)
	if !res.Cancelled || res.Success || kind != "reencode" || file != "clip.mp4" {
		t.Fatalf("declined reencode = %v (%s, %s)", res, kind, file)
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "clip.mp4")); string(got) != "prior mp4" {
		t.Fatalf("clip.mp4 overwritten despite cancel: %q", got)
	}

	res, kind, file = runWithDecision(reencodeReq, true)
	if !res.Success || res.Cancelled || kind != "reencode" || file != "clip.mp4" {
		t.Fatalf("approved reencode = %v (%s, %s)", res, kind, file)
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "clip.mp4")); string(got) != "encoded" {
		t.Fatalf("clip.mp4 not replaced after approval: %q", got)
	}
}

func TestClassicPlaylistConfirmationAndBatchReencode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses executable shell fixtures")
	}
	tools := t.TempDir()
	for tool, script := range map[string]string{
		"yt-dlp": `case " $* " in
  *' --flat-playlist '*)
    printf '%s\n' '{"_type":"playlist","title":"Evening Mix","playlist_count":2,"entries":[{},{}]}'
    exit 0 ;;
  *' --list-formats '*)
    case " $* " in
      *' --playlist-items 1 '*) printf '[info] Available formats for one:\nID EXT\n18 mp4\n' ;;
      *) printf '[info] Available formats for one:\nID EXT\n18 mp4\n\n[info] Available formats for two:\nID EXT\n22 mp4\n' ;;
    esac
    exit 0 ;;
  *' --write-info-json '*)
    printf '{}\n' > 1.info.json
    printf '{}\n' > 2.info.json
    printf '1\t"One.mkv"\n2\t"Two.mkv"\n'
    exit 0 ;;
esac
case " $* " in
  *'1.info.json'*)
    case " $* " in
      *' --skip-download '*) ;;
      *) printf 'video1' > One.mkv ;;
    esac
    printf 'cover1' > One.jpg ;;
  *'2.info.json'*)
    case " $* " in
      *' --skip-download '*) ;;
      *) printf 'video2' > Two.mkv ;;
    esac
    printf 'cover2' > Two.jpg ;;
esac`,
		"ffprobe": `printf '{"streams":[{"width":640,"height":480}],"format":{"duration":"1"}}'`,
		"ffmpeg": `for out do :; done
printf 'encoded:%s' "$(basename "$out")" > "$out"`,
	} {
		if err := os.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}

	runChoiceFor := func(d *Desktop, req ClassicRequest, handler func(view) string) (ClassicResult, []view) {
		var events []view
		var ctx context.Context
		w := chatTestWindow{
			queryTestWindow: queryTestWindow{id: 1},
			onEvent: func(event *application.CustomEvent) {
				if event.Name != "classic-confirm" {
					return
				}
				data, _ := event.Data.(view)
				events = append(events, data)
				id, _ := data["requestId"].(string)
				choice := handler(data)
				go d.ConfirmChoice(ctx, id, choice)
			},
		}
		ctx = context.WithValue(t.Context(), application.WindowKey, w)
		res, err := d.Classic(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res, events
	}

	newDesktop := func() (*Desktop, string) {
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, "One.mkv"), []byte("preexisting"), 0600); err != nil {
			t.Fatal(err)
		}
		profile := t.TempDir()
		d := &Desktop{profile: profile, core: backend.New(profile, tools)}
		if err := d.core.Preferences.Update(func(p *settings.Preferences) error {
			p.Folder = folder
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return d, folder
	}

	playlistURL := "https://www.youtube.com/playlist?list=PLevening"
	d, _ := newDesktop()
	res, events := runChoiceFor(d, ClassicRequest{Action: "formats", URL: playlistURL}, func(ev view) string {
		if ev["kind"] != "playlist" || ev["action"] != "formats" || ev["count"] != 2 {
			t.Fatalf("unexpected formats confirm payload: %v", ev)
		}
		return "cancel"
	})
	if !res.Cancelled || res.Success || len(events) != 1 {
		t.Fatalf("cancelled formats = %v", res)
	}

	res, _ = runChoiceFor(d, ClassicRequest{Action: "formats", URL: playlistURL}, func(view) string {
		return "first"
	})
	outputText := res.Output
	if !res.Success || strings.Count(outputText, "[info] Available formats for ") != 1 {
		t.Fatalf("first-only formats = %v", res)
	}

	t.Run("declined overwrite during batch reencode keeps partial outputs and cleanup", func(t *testing.T) {
		d, folder := newDesktop()
		res, events := runChoiceFor(d, ClassicRequest{Action: "download-to-reencode", URL: playlistURL}, func(ev view) string {
			if ev["kind"] != "playlist" || ev["action"] != "download-to-reencode" {
				t.Fatalf("unexpected download confirm payload: %v", ev)
			}
			return "all"
		})
		reencodeFiles := res.ReencodeFiles
		if !res.Success || !slices.Equal(reencodeFiles, []string{"One.mkv", "Two.mkv"}) || len(events) != 1 {
			t.Fatalf("playlist download-to-reencode = %v", res)
		}
		if err := os.WriteFile(filepath.Join(folder, "Two.mp4"), []byte("prior two"), 0600); err != nil {
			t.Fatal(err)
		}
		res, events = runChoiceFor(d, ClassicRequest{Action: "reencode", Files: reencodeFiles}, func(ev view) string {
			if ev["kind"] != "reencode" || ev["file"] != "Two.mp4" {
				t.Fatalf("unexpected batch reencode overwrite confirm: %v", ev)
			}
			return "cancel"
		})
		tmp := res.TmpFiles
		existing := res.ExistingFiles
		slices.Sort(tmp)
		if !res.Cancelled || res.Success || len(events) != 1 ||
			!slices.Equal(tmp, []string{"One.jpg"}) || !slices.Equal(existing, []string{"One.mkv"}) {
			t.Fatalf("declined item 2 batch reencode = %v", res)
		}
		if got, _ := os.ReadFile(filepath.Join(folder, "Two.mp4")); string(got) != "prior two" {
			t.Fatalf("Two.mp4 replaced despite cancel: %q", got)
		}
	})

	t.Run("approved batch reencode processes all playlist items and tracks reused files", func(t *testing.T) {
		d, folder := newDesktop()
		res, _ := runChoiceFor(d, ClassicRequest{Action: "download-to-reencode", URL: playlistURL}, func(view) string {
			return "all"
		})
		reencodeFiles := res.ReencodeFiles
		if !res.Success || !slices.Equal(reencodeFiles, []string{"One.mkv", "Two.mkv"}) {
			t.Fatalf("playlist download-to-reencode = %v", res)
		}
		if err := os.WriteFile(filepath.Join(folder, "Two.mp4"), []byte("prior two"), 0600); err != nil {
			t.Fatal(err)
		}
		res, events := runChoiceFor(d, ClassicRequest{Action: "reencode", Files: reencodeFiles}, func(ev view) string {
			if ev["kind"] != "reencode" || ev["file"] != "Two.mp4" {
				t.Fatalf("unexpected batch reencode overwrite confirm: %v", ev)
			}
			return "allow"
		})
		tmp := res.TmpFiles
		existing := res.ExistingFiles
		outFiles := res.Files
		slices.Sort(tmp)
		if !res.Success || !slices.Equal(outFiles, []string{"One.mp4", "Two.mp4"}) ||
			!slices.Equal(tmp, []string{"One.jpg", "Two.jpg", "Two.mkv"}) || !slices.Equal(existing, []string{"One.mkv"}) || len(events) != 1 {
			t.Fatalf("approved batch reencode = %v", res)
		}
	})
}
