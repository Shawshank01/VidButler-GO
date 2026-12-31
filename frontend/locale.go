// Package frontend shares the renderer's translation catalog with native dialogs.
package frontend

import (
	_ "embed"
	"strings"
)

//go:embed src/i18n/catalog.cts
var catalog string

var dialogCatalog = func() string { return catalog }

var languageCodes = strings.Fields("en de fr es it pl nl pt zh-Hans zh-Hant ja ru uk")

func ResolveLanguage(preferences ...string) string {
	for _, value := range preferences {
		code, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(value, "_", "-")), ".")
		base, _, _ := strings.Cut(code, "-")
		if base == "zh" {
			for _, part := range strings.Split(code, "-")[1:] {
				if part == "hant" || part == "tw" || part == "hk" || part == "mo" {
					return "zh-Hant"
				}
			}
			return "zh-Hans"
		}
		for _, supported := range languageCodes {
			if base == supported {
				return supported
			}
		}
	}
	return "en"
}

func Translate(language, key string) string {
	for line := range strings.SplitSeq(dialogCatalog(), "\n") {
		if values, ok := strings.CutPrefix(line, key+"|"); ok {
			columns := strings.Split(values, "|")
			for i, code := range languageCodes {
				if code == language && i < len(columns) {
					return strings.ReplaceAll(columns[i], `\n`, "\n")
				}
			}
			return columns[0]
		}
	}
	return key
}
