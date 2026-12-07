package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func chooseDownloadFolder(w application.Window) (string, error) {
	return application.Get().Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(w).PromptForSingleSelection()
}

func needsDownloadFolder(p settings.Preferences) bool {
	if p.Folder == "" {
		return !p.FolderPrompted
	}
	info, err := os.Stat(p.Folder)
	return err != nil || !info.IsDir()
}

func initialDownloadFolder(p settings.Preferences) string {
	if !needsDownloadFolder(p) {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(downloadsDirectory(home), "VidButler")
}

func (d *Desktop) SetupDownloadFolder(ctx context.Context, choice string) (string, error) {
	ctx, task, finish, err := d.begin(ctx, false)
	if err != nil {
		return "", err
	}
	defer finish()
	p, err := d.core.Preferences.Read()
	if err != nil {
		return "", err
	}
	folder := initialDownloadFolder(p)
	if folder == "" {
		return p.Folder, nil
	}
	switch choice {
	case "create":
		if err = os.MkdirAll(folder, 0755); err != nil {
			return "", err
		}
	case "choose":
		folder, err = chooseDownloadFolder(task.window)
		if err != nil {
			return "", err
		}
	case "cancel":
		folder = ""
	default:
		return "", errors.New("unknown download folder choice")
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	err = d.core.Preferences.Update(func(p *settings.Preferences) error {
		if folder != "" {
			p.Folder = folder
		}
		p.FolderPrompted = true
		return nil
	})
	return folder, err
}
