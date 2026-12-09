package logging

import (
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Short strings can match ordinary words. Structured credentials are always masked.
const minSecretLength = 6

var webAddress = regexp.MustCompile(`(?i)(?:https?|socks[45]h?)://[^\s<>"']+`)
var authHeader = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[^\s"',}]+`)
var secretAssignment = regexp.MustCompile(`(?i)(\b(?:api[_-]?key|x-goog-api-key|authorization|password|secret|proxy-authorization|cookie)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;}]+)`)

// RedactSecrets removes credentials from diagnostic text and URLs.
func RedactSecrets(text string, secrets ...string) string {
	keys := slices.Clone(secrets)
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	for _, key := range keys {
		if utf8.RuneCountInString(key) >= minSecretLength {
			text = strings.ReplaceAll(text, key, "***")
		}
	}
	text = webAddress.ReplaceAllStringFunc(text, func(address string) string {
		u, err := url.Parse(address)
		if err != nil {
			return "[redacted URL]"
		}
		u.User = nil
		u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
		return u.String()
	})
	text = authHeader.ReplaceAllString(text, "$1 ***")
	return secretAssignment.ReplaceAllString(text, "${1}***")
}

func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: slog.LevelWarn,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			switch strings.ToLower(attr.Key) {
			case "apikey", "api_key", "api-key", "key", "x-goog-api-key", "authorization", "proxy-authorization", "password", "secret", "cookie", "body", "headers":
				return slog.String(attr.Key, "***")
			}
			switch attr.Value.Kind() {
			case slog.KindString:
				return slog.String(attr.Key, RedactSecrets(attr.Value.String()))
			case slog.KindAny:
				return slog.String(attr.Key, RedactSecrets(fmt.Sprint(attr.Value.Any())))
			}
			return attr
		},
	}))
}
