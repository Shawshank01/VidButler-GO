//go:build !production

package frontend

import (
	"os"
	"testing"
)

func TestLiveDialogCatalog(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FRONTEND_DEVSERVER_URL", "http://localhost:9245")
	if dialogCatalog() != catalog {
		t.Fatal("expected the embedded fallback")
	}
	if err := os.MkdirAll("frontend/src/i18n", 0700); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"First", "Second"} {
		if err := os.WriteFile("frontend/src/i18n/catalog.cts", []byte("example|"+label+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := Translate("en", "example"); got != label {
			t.Fatal(got)
		}
	}
	t.Setenv("FRONTEND_DEVSERVER_URL", "")
	if dialogCatalog() != catalog {
		t.Fatal("expected the embedded catalog outside Wails dev")
	}
}
