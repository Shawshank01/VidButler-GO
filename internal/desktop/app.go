package desktop

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/logging"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

func NewApp(core *backend.Backend, profile string, handler http.Handler, build BuildInfo) (*application.App, *application.WebviewWindow) {
	const mainWindowName = "vidbutler"
	executable, _ := os.Executable()
	d := &Desktop{core: core, profile: profile, build: build}
	d.core.Media.OnProgress = d.progress
	logger := logging.New(os.Stderr)
	slog.SetDefault(logger)
	webProfile := filepath.Join(profile, "webview-data")
	app := application.New(application.Options{
		Name: build.Name,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.vidbutler.go",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				application.InvokeAsync(func() {
					win, ok := application.Get().Window.GetByName(mainWindowName)
					if !ok || win.NativeWindow() == nil {
						return
					}
					win.UnMinimise()
					if !win.IsVisible() {
						win.Show()
					}
					win.Focus()
				})
			},
		},
		LogLevel: slog.LevelWarn, Logger: logger, Services: []application.Service{application.NewService(d)},
		Assets:  application.AssetOptions{Handler: handler, Middleware: runtimeBoundary},
		Mac:     application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Windows: application.WindowsOptions{WebviewUserDataPath: webProfile},
		PostShutdown: func() {
			d.mu.Lock()
			clear := d.clearWebData
			d.mu.Unlock()
			if clear {
				var err error
				for range 5 {
					if err = os.RemoveAll(webProfile); err == nil {
						return
					}
					time.Sleep(100 * time.Millisecond)
				}
				slog.Warn("Could not remove the closed WebView profile", "error", err)
			}
		},
	})
	d.packaging = detectPackaging(executable, !app.Env.Info().Debug)
	installer, err := initInstaller(app.Updater, build, d.packaging)
	if err != nil {
		slog.Warn("Automatic updates unavailable", "error", err)
	}
	d.updates = &appUpdates{current: build.Version, artifact: d.packaging.artifact, installer: installer, client: http.DefaultClient, endpoint: releaseAPI}
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{Name: mainWindowName, Title: build.Name, Width: 1080, Height: 800, URL: "/"})
	d.manageWindow(app, win)
	if installer != nil {
		setProgress := nativeUpdateProgress(win)
		d.clearUpdateProgress = func() { application.InvokeAsync(func() { setProgress(-1) }) }
		app.OnShutdown(func() {
			if d.updates.exitState.CompareAndSwap(updateRunning, updateQuitting) {
				removeStagedUpdate(app.Updater)
			}
		})
		app.Event.On(updater.EventDownloadProgress, func(event *application.CustomEvent) {
			if progress, ok := event.Data.(updater.Progress); ok {
				emit(win, "app-update-progress", progress)
				application.InvokeAsync(func() {
					// Queued updates can arrive after the download has finished.
					if app.Updater.State() == updater.StateDownloading {
						fraction := 0.0
						if progress.Total > 0 {
							fraction = min(1, max(0, float64(progress.Written)/float64(progress.Total)))
						}
						setProgress(fraction)
					}
				})
			}
		})
	}
	win.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) { d.cancelWindow(win) })
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { d.cancelWindow(win) })
	for _, ev := range []events.WindowEventType{events.Mac.WebViewDidStartProvisionalNavigation, events.Mac.WebViewWebContentProcessDidTerminate, events.Linux.WindowLoadStarted, events.Windows.WebViewNavigationCompleted} {
		win.OnWindowEvent(ev, func(*application.WindowEvent) { d.cancelWindow(win) })
	}
	return app, win
}
