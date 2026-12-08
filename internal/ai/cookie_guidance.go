package ai

import (
	"runtime"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

func macCookieGuidance(err error) (detail, guidance string) {
	if runtime.GOOS != "darwin" {
		return "", ""
	}
	cookies, ok := media.CookieAccessFromError(err)
	if !ok {
		return "", ""
	}
	browser := cookies.Browser
	intro := "macOS is blocking access to " + browser + "’s cookie database."
	if !cookies.Denied {
		intro = "macOS may be blocking access to " + browser + "’s cookie database. A missing database can also mean the browser profile has no saved cookies. Open " + browser + " and check that profile first."
	}
	return "Could not read " + browser + " cookies.", intro + "\n\n" +
		"1. Open System Settings → Privacy & Security → Files & Folders. Allow VidButler to access " + browser + "’s app data if the option appears. If you launched VidButler from a terminal or VS Code, check that app’s entry.\n\n" +
		"2. Fully quit and reopen VidButler, then retry. If you launched it from a terminal or VS Code, quit and reopen that app too.\n\n" +
		"3. If access is still blocked, you can grant the installed VidButler app Full Disk Access in Privacy & Security, then quit, reopen, and retry. This grants broader access to your files."
}
