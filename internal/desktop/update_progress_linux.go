package desktop

import (
	"os"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func nativeUpdateProgress(_ *application.WebviewWindow) func(float64) {
	return func(fraction float64) {
		if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return
		}
		conn, err := dbus.SessionBus()
		if err != nil {
			return
		}
		// The URI matches the desktop entry shipped with the AppImage.
		_ = conn.Emit("/com/canonical/unity/launcherentry/vidbutler", "com.canonical.Unity.LauncherEntry.Update",
			"application://VidButler.desktop", map[string]dbus.Variant{
				"progress-visible": dbus.MakeVariant(fraction >= 0), "progress": dbus.MakeVariant(max(0, fraction)),
			})
	}
}
