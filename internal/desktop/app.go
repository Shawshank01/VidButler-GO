package desktop

import (
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"log/slog"
	"net/http"
)

func NewApp(core *backend.Backend, profile string, handler http.Handler) (*application.App, *application.WebviewWindow) {
	d := &Desktop{core: core, profile: profile}
	d.core.Media.OnProgress = d.progress
	app := application.New(application.Options{Name: "VidButler", SingleInstance: &application.SingleInstanceOptions{UniqueID: "com.vidbutler.go"}, LogLevel: slog.LevelWarn, Logger: slog.New(slog.DiscardHandler), Services: []application.Service{application.NewService(d)}, Assets: application.AssetOptions{Handler: handler, Middleware: runtimeBoundary}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true}})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{Name: "vidbutler", Title: "VidButler", Width: 1080, Height: 800, URL: "/"})
	win.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) { d.cancelWindow(win) })
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { d.cancelWindow(win) })
	for _, ev := range []events.WindowEventType{events.Mac.WebViewDidStartProvisionalNavigation, events.Mac.WebViewWebContentProcessDidTerminate, events.Linux.WindowLoadStarted, events.Windows.WebViewNavigationCompleted} {
		win.OnWindowEvent(ev, func(*application.WindowEvent) { d.cancelWindow(win) })
	}
	return app, win
}
