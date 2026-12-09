//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func showDownloadFolderPicker(w application.Window, title, button string) (string, error) {
	return application.Get().Dialog.OpenFile().SetTitle(title).SetButtonText(button).
		CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(w).PromptForSingleSelection()
}

func downloadsDirectory(home string) string {
	if runtime.GOOS == "linux" {
		if config, err := os.UserConfigDir(); err == nil {
			if data, err := os.ReadFile(filepath.Join(config, "user-dirs.dirs")); err == nil {
				if path := xdgDownloadsDirectory(string(data), home); path != "" {
					return path
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

func xdgDownloadsDirectory(config, home string) string {
	for line := range strings.SplitSeq(config, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR=")
		if !ok {
			continue
		}
		path, err := strconv.Unquote(value)
		if err != nil {
			continue
		}
		if path == "$HOME" {
			return home
		}
		if rel, ok := strings.CutPrefix(path, "$HOME/"); ok {
			return filepath.Join(home, rel)
		}
		if filepath.IsAbs(path) {
			return path
		}
	}
	return ""
}
