package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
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

const verifiedDevWindowSize = "dev window size verified: "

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
	for _, action := range []string{"resize", "reopen", "maximise", "reopen after maximise"} {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), "FRONTEND_DEVSERVER_URL="+server.URL, "VIDBUTLER_WINDOW_SMOKE_PROFILE="+profile, "VIDBUTLER_WINDOW_SMOKE_ACTION="+action)
		output, err := cmd.CombinedOutput()
		cancel()
		_, sizeText, found := strings.Cut(string(output), verifiedDevWindowSize)
		var want settings.WindowSize
		fields, scanErr := fmt.Sscanf(sizeText, "%dx%d", &want.Width, &want.Height)
		if err != nil || !found || fields != 2 || scanErr != nil || !want.Valid() {
			t.Fatalf("%s: %v\n%s", action, err, output)
		}
		if runtime.GOOS == "linux" && (action == "maximise" || action == "reopen after maximise") {
			want = resizedDevWindowSize
			want.Maximised = true
		}
		prefs, err := settings.New(profile).Read()
		if err != nil || prefs.WindowSize == nil || *prefs.WindowSize != want {
			t.Fatalf("%s: window size was not saved on close: got %v, want %v (read error: %v)", action, prefs.WindowSize, want, err)
		}
	}
}

func nativeDevWindow(profile string) error {
	core := backend.New(profile, "")
	prefs, err := core.Preferences.Read()
	if err != nil || prefs.WindowSize == nil {
		return fmt.Errorf("could not read initial window size: %v, %v", prefs.WindowSize, err)
	}
	want := *prefs.WindowSize
	d := &Desktop{core: core}
	app := application.New(application.Options{
		Name:   "VidButler window size test",
		Mac:    application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Assets: application.AssetOptions{Handler: http.NotFoundHandler()},
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{Width: 1080, Height: 800, URL: "/"})
	d.manageWindow(app, win)
	action := os.Getenv("VIDBUTLER_WINDOW_SMOKE_ACTION")
	var once sync.Once
	win.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
		once.Do(func() {
			defer win.Close()
			w, h := win.Size()
			if runtime.GOOS == "linux" && action == "reopen after maximise" {
				deadline := time.Now().Add(2 * time.Second)
				for !win.IsMaximised() {
					if time.Now().After(deadline) {
						fmt.Fprintln(os.Stderr, "window did not reopen maximised")
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				w, h = win.Size()
			} else if w != want.Width || h != want.Height {
				fmt.Fprintf(os.Stderr, "opened at %dx%d, want %dx%d\n", w, h, want.Width, want.Height)
				return
			}
			switch action {
			case "resize":
				win.SetSize(resizedDevWindowSize.Width, resizedDevWindowSize.Height)
				w, h = win.Size()
				if w != resizedDevWindowSize.Width || h != resizedDevWindowSize.Height {
					fmt.Fprintf(os.Stderr, "could not resize window: got %dx%d\n", w, h)
					return
				}
			case "maximise":
				win.Maximise()
				deadline := time.Now().Add(2 * time.Second)
				lastChange := time.Now()
				for {
					width, height := win.Size()
					if width != w || height != h {
						lastChange = time.Now()
						w, h = width, height
					}
					// AppKit can report maximised before the resize animation ends.
					if win.IsMaximised() && (w != want.Width || h != want.Height) && time.Since(lastChange) >= 150*time.Millisecond {
						break
					}
					if time.Now().After(deadline) {
						fmt.Fprintln(os.Stderr, "window did not maximise")
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			fmt.Printf("%s%dx%d\n", verifiedDevWindowSize, w, h)
		})
	})
	return app.Run()
}
