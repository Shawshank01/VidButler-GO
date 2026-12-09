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
	deps := result["dependencies"].([]view)
	if result["allInstalled"] != true || len(deps) != 2 || deps[1]["hasSubtitlesFilter"] != true {
		t.Fatal(result)
	}
	for _, dep := range deps {
		if dep["installed"] != true || dep["version"] != "Version unavailable" {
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
	if err != nil || view["browser"] != "firefox" || view["downloadFolder"] != downloads ||
		view["proxyType"] != "socks5" || view["systemLanguage"] == "" {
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
