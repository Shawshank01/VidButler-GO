package desktop

import (
	"os"
	"strings"

	ui "github.com/Shawshank01/VidButler-GO/frontend"
)

func systemLanguage() string {
	preferences := preferredLanguages()
	for _, name := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		preferences = append(preferences, strings.Split(os.Getenv(name), ":")...)
	}
	return ui.ResolveLanguage(preferences...)
}
