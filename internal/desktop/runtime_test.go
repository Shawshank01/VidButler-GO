package desktop

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRuntimeBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, origin, window, body string
		status                     int
	}{{"native", "wails://localhost", "vidbutler", `{"object":0,"method":0}`, 204}, {"window", "wails://localhost", "other", `{"object":0}`, 403}, {"origin", "https://example.test", "vidbutler", `{"object":0}`, 403}, {"browser", "wails://localhost", "vidbutler", `{"object":9}`, 403}, {"malformed", "wails://localhost", "vidbutler", `{}`, 403}} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://localhost/wails/runtime", strings.NewReader(tc.body))
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("x-wails-window-name", tc.window)
			w := httptest.NewRecorder()
			runtimeBoundary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatal(w.Code)
			}
		})
	}
}
