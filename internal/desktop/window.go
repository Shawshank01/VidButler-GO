package desktop

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func (d *Desktop) manageWindow(app *application.App, win *application.WebviewWindow) {
	prefs, _ := d.core.Preferences.Read()
	// Native measurements and lifecycle changes are serialized on the UI thread.
	var ready, closing bool
	var last settings.WindowSize

	var saveMu sync.Mutex
	var pending settings.WindowSize
	var timer *time.Timer
	savePending := func() {
		size := pending
		if !size.Valid() {
			return
		}
		err := d.core.Preferences.Update(func(p *settings.Preferences) error {
			p.WindowSize = &size
			return nil
		})
		if err != nil && !errors.Is(err, settings.ErrDeleted) {
			slog.Warn("Could not save window size", "error", err)
			return
		}
		pending = settings.WindowSize{}
	}

	win.RegisterHook(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		application.InvokeSync(func() {
			if ready || closing {
				return
			}
			last.Width, last.Height = win.Size()
			if prefs.WindowSize != nil {
				screen, err := win.GetScreen()
				if err == nil && screen != nil && screen.WorkArea.Width > 0 && screen.WorkArea.Height > 0 {
					size := *prefs.WindowSize
					size.Width = min(size.Width, screen.WorkArea.Width)
					size.Height = min(size.Height, screen.WorkArea.Height)
					if size != last {
						win.SetSize(size.Width, size.Height)
						win.Center()
					}
					last = size
				}
			}
			win.Focus()
			ready = true
		})
	})

	captureSize := func(final bool) {
		application.InvokeSync(func() {
			if closing {
				return
			}
			closing = final
			if !ready {
				return
			}
			var size settings.WindowSize
			if !win.IsMinimised() && !win.IsMaximised() && !win.IsFullscreen() {
				size.Width, size.Height = win.Size()
			}
			saveMu.Lock()
			defer saveMu.Unlock()
			if size.Valid() && size != last {
				last, pending = size, size
				if timer != nil {
					timer.Stop()
				}
				if !final {
					timer = time.AfterFunc(300*time.Millisecond, func() {
						saveMu.Lock()
						defer saveMu.Unlock()
						if pending == size {
							savePending()
						}
					})
				}
			}
			if final {
				if timer != nil {
					timer.Stop()
				}
				savePending()
			}
		})
	}
	win.RegisterHook(events.Common.WindowDidResize, func(*application.WindowEvent) { captureSize(false) })
	// The close hook runs before Wails destroys the window. App quit can take a separate path.
	win.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { captureSize(true) })
	app.OnShutdown(func() { captureSize(true) })
}
