package desktop

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func downloadsDirectory(home string) string {
	if path, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY); err == nil && filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(home, "Downloads")
}
