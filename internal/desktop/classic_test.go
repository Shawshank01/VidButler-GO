package desktop

import (
	"os"
	"path/filepath"
	"slices"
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
