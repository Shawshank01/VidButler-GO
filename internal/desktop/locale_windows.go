package desktop

import "golang.org/x/sys/windows"

func preferredLanguages() []string {
	languages, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	return languages
}
