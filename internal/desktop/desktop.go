package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type view = map[string]any

type Desktop struct {
	cleanupFolder       string
	cleanupOwner        uint
	offered             map[string]os.FileInfo
	reusedFolder        string
	reusedOwner         uint
	reused              map[string]os.FileInfo
	core                *backend.Backend
	profile             string
	build               BuildInfo
	packaging           packaging
	updates             *appUpdates
	clearUpdateProgress func()
	mu                  sync.Mutex
	profileMu           sync.Mutex
	updateCleanup       sync.Mutex
	task                *activeTask
	queries             map[uint]*activeTask
	clearWebData        bool
}

func window(ctx context.Context) (application.Window, error) {
	w, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || w == nil {
		return nil, errors.New("desktop window required")
	}
	return w, nil
}

func emit(w application.Window, event string, data any) {
	w.DispatchWailsEvent(&application.CustomEvent{Name: event, Data: data})
}

func (d *Desktop) OpenExternal(address string) bool {
	address = strings.TrimSpace(address)
	u, e := url.Parse(address)
	httpURL := e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
	privacy := runtime.GOOS == "darwin" && (address == "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders" ||
		address == "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders")
	return (httpURL || privacy) && application.Get().Browser.OpenURL(address) == nil
}
