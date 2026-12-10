package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var initialDevWindowSize = settings.WindowSize{Width: 900, Height: 570}
var resizedDevWindowSize = settings.WindowSize{Width: 940, Height: 605}

func TestMain(m *testing.M) {
	if profile := os.Getenv("VIDBUTLER_WINDOW_SMOKE_PROFILE"); profile != "" {
		if err := nativeDevWindow(profile); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestNativeDevWindowSize(t *testing.T) {
	if os.Getenv("VIDBUTLER_WINDOW_SMOKE") != "1" {
		t.Skip("set VIDBUTLER_WINDOW_SMOKE=1 to test closing and reopening a native dev window")
	}
	profile := t.TempDir()
	if err := settings.New(profile).Update(func(p *settings.Preferences) error {
		p.WindowSize = &initialDevWindowSize
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Match the dev server path while leaving the renderer runtime unloaded.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>VidButler window size test</title>")
	}))
	defer server.Close()
	for _, action := range []string{"resize", "reopen"} {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), "FRONTEND_DEVSERVER_URL="+server.URL, "VIDBUTLER_WINDOW_SMOKE_PROFILE="+profile, "VIDBUTLER_WINDOW_SMOKE_ACTION="+action)
		output, err := cmd.CombinedOutput()
		cancel()
		if err != nil || !strings.Contains(string(output), "dev window size verified") {
			t.Fatalf("%s: %v\n%s", action, err, output)
		}
		prefs, err := settings.New(profile).Read()
		if err != nil || prefs.WindowSize == nil || *prefs.WindowSize != resizedDevWindowSize {
			t.Fatalf("%s: window size was not saved on close: %v, %v", action, prefs.WindowSize, err)
		}
	}
}

func nativeDevWindow(profile string) error {
	core := backend.New(profile, "")
	d := &Desktop{core: core}
	app := application.New(application.Options{
		Name:   "VidButler window size test",
		Mac:    application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Assets: application.AssetOptions{Handler: http.NotFoundHandler()},
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{Width: 1080, Height: 800, URL: "/"})
	d.manageWindow(app, win)
	resize := os.Getenv("VIDBUTLER_WINDOW_SMOKE_ACTION") == "resize"
	want := resizedDevWindowSize
	if resize {
		want = initialDevWindowSize
	}
	var once sync.Once
	win.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
		once.Do(func() {
			w, h := win.Size()
			if w != want.Width || h != want.Height {
				fmt.Fprintf(os.Stderr, "opened at %dx%d, want %dx%d\n", w, h, want.Width, want.Height)
			} else {
				if resize {
					win.SetSize(resizedDevWindowSize.Width, resizedDevWindowSize.Height)
				}
				fmt.Println("dev window size verified")
			}
			win.Close()
		})
	})
	return app.Run()
}
