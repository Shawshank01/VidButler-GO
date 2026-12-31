//go:build !production

package frontend

import "os"

func init() {
	dialogCatalog = liveDialogCatalog
}

// Wails runs the app from the project root. Native dialogs share the live
// catalog with the WebView even when a frontend edit doesn't rebuild Go.
func liveDialogCatalog() string {
	if os.Getenv("FRONTEND_DEVSERVER_URL") != "" {
		if data, err := os.ReadFile("frontend/src/i18n/catalog.cts"); err == nil && len(data) > 0 {
			return string(data)
		}
	}
	return catalog
}
