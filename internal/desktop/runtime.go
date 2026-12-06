package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Only the generated Go calls and their cancellation are needed by this renderer.
// Keep generic browser, clipboard and window operations behind our typed service.
func runtimeBoundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		if r.URL.Path != "/wails/runtime" {
			next.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "untrusted origin", 403)
				return
			}
		}
		if r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("x-wails-window-name") != "vidbutler" || r.Header.Get("x-wails-chunk-id") != "" {
			http.Error(w, "unsupported runtime request", 403)
			return
		}
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
		if e != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		var op struct {
			Object *int `json:"object"`
		}
		if json.Unmarshal(body, &op) != nil || op.Object == nil || (*op.Object != 0 && *op.Object != 10) {
			http.Error(w, "unsupported runtime operation", 403)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}
