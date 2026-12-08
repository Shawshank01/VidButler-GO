package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	ui "github.com/Shawshank01/VidButler-GO/frontend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

var errManagedDownloadFolder = errors.New("download folder overlaps VidButler’s managed data")

func (d *Desktop) chooseDownloadFolder(w application.Window) (string, error) {
	dialogs := application.Get().Dialog
	folder, err := dialogs.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(w).PromptForSingleSelection()
	if err != nil || folder == "" {
		return "", err
	}
	if err = d.validateDownloadFolder(folder); err == nil {
		return folder, nil
	}
	if !errors.Is(err, errManagedDownloadFolder) {
		return "", err
	}
	prefs, _ := d.core.Preferences.Read()
	language := ui.ResolveLanguage(prefs.Language, systemLanguage())
	dialog := dialogs.Warning().SetTitle(ui.Translate(language, "chooseOtherFolder")).
		SetMessage(ui.Translate(language, "managedFolder")).AttachToWindow(w)
	ok := dialog.AddButton(ui.Translate(language, "ok"))
	dialog.SetDefaultButton(ok)
	dialog.SetCancelButton(ok)
	dialog.Show()
	return "", nil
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
		if err = d.validateDownloadFolder(folder); err != nil {
			return "", err
		}
		if err = os.MkdirAll(folder, 0755); err != nil {
			return "", err
		}
	case "choose":
		folder, err = d.chooseDownloadFolder(task.window)
		if err != nil {
			return "", err
		}
	case "cancel":
		folder = ""
	default:
		return "", errors.New("unknown download folder choice")
	}
	if folder != "" {
		if err = d.validateDownloadFolder(folder); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	err = d.changeProfile(func() error {
		return d.core.Preferences.Update(func(p *settings.Preferences) error {
			if folder != "" {
				p.Folder = folder
			}
			p.FolderPrompted = true
			return nil
		})
	})
	return folder, err
}

// Resolve the nearest existing parent as well, so an uncreated path through a symlink is checked.
func resolveFolderPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("could not resolve folder path")
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	resolved, err = resolveFolderPath(parent)
	return filepath.Join(resolved, filepath.Base(path)), err
}

func (d *Desktop) validateDownloadFolder(folder string) error {
	if !filepath.IsAbs(folder) || strings.ContainsRune(folder, 0) {
		return errors.New("invalid download folder")
	}
	profile, err := resolveFolderPath(d.profile)
	if err != nil {
		return err
	}
	resolved, err := resolveFolderPath(folder)
	if err != nil {
		return err
	}
	for _, pair := range [][2]string{{d.profile, folder}, {profile, resolved}} {
		parent, child := pair[0], pair[1]
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			parent, child = strings.ToLower(parent), strings.ToLower(child)
		}
		if rel, err := filepath.Rel(parent, child); err == nil && filepath.IsLocal(rel) {
			return errManagedDownloadFolder
		}
	}
	if info, err := os.Stat(folder); err == nil && !info.IsDir() {
		return errors.New("download folder must be a directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
