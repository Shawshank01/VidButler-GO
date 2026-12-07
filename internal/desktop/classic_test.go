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
