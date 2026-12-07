package desktop

import (
	"path/filepath"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/settings"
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

func TestHasSubtitlesFilter(t *testing.T) {
	without := "Filters:\n .. ass V->V Render ASS subtitles\n"
	if hasSubtitlesFilter(without) {
		t.Fatal("ASS filter was mistaken for subtitles")
	}
	if !hasSubtitlesFilter(without + " .. subtitles V->V Render text subtitles\n") {
		t.Fatal("subtitles filter was missed")
	}
}
