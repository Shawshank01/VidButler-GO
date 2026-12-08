package media

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

type CookieAccess struct {
	Browser string
	Denied  bool
}

func CookieAccessFromError(err error) (CookieAccess, bool) {
	var diagnostic *diagnosticError
	if errors.As(err, &diagnostic) && diagnostic.cookies.Browser != "" {
		return diagnostic.cookies, true
	}
	return CookieAccess{}, false
}

var cookieDatabaseRead = regexp.MustCompile(`^(?:cannot|could not|unable to) (?:read|open|copy) (?:the )?cook(?:ie|ies) database\b`)

func classifyCookieAccess(args []string, output []byte) CookieAccess {
	index := slices.Index(args, "--cookies-from-browser")
	if index < 0 || index+1 == len(args) {
		return CookieAccess{}
	}
	browser := args[index+1]
	label := map[string]string{"brave": "Brave", "chrome": "Chrome", "firefox": "Firefox", "safari": "Safari"}[browser]
	if label == "" {
		return CookieAccess{}
	}
	var missing bool
	for line := range strings.SplitSeq(string(output), "\n") {
		message, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(line)), "error:")
		if !ok {
			continue
		}
		message = strings.TrimSpace(message)
		if strings.HasPrefix(message, "could not find "+browser+" cookies database") {
			missing = true
		}
		if (strings.Contains(message, "operation not permitted") || strings.Contains(message, "permission denied") || strings.Contains(message, "full disk access")) &&
			(strings.HasPrefix(message, "cannot read "+browser+" cookies:") ||
				strings.HasPrefix(message, "could not read "+browser+" cookies:") || cookieDatabaseRead.MatchString(message)) {
			return CookieAccess{Browser: label, Denied: true}
		}
	}
	if missing {
		return CookieAccess{Browser: label}
	}
	return CookieAccess{}
}
