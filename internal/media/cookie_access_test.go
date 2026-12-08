package media

import "testing"

func TestClassifyCookieAccess(t *testing.T) {
	for _, tc := range []struct {
		browser, stderr string
		want            CookieAccess
	}{
		{"safari", "ERROR: could not find Safari cookies database at /private/cookies", CookieAccess{Browser: "Safari"}},
		{"brave", "ERROR: cannot read Brave cookies: Operation not permitted: /private/cookies", CookieAccess{"Brave", true}},
		{"chrome", "ERROR: could not copy the cookie database: Permission denied", CookieAccess{"Chrome", true}},
		{"firefox", "ERROR: could not find Safari cookies database", CookieAccess{}},
		{"brave", "ERROR: unable to open video titled cookies: permission denied", CookieAccess{}},
		{"brave", "WARNING: could not find Brave cookies database", CookieAccess{}},
		{"", "ERROR: could not find Brave cookies database", CookieAccess{}},
	} {
		var args []string
		if tc.browser != "" {
			args = []string{"--cookies-from-browser", tc.browser}
		}
		if got := classifyCookieAccess(args, []byte(tc.stderr)); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.stderr, got, tc.want)
		}
	}
}
