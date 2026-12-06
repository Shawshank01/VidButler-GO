package settings

import (
	"errors"
	"github.com/zalando/go-keyring"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAtomicUpdates(t *testing.T) {
	s := New(t.TempDir())
	var wg sync.WaitGroup
	for _, provider := range []string{"cohere", "gemini", "ollama"} {
		wg.Go(func() {
			if e := s.Update(func(p *Preferences) error { p.Configs[provider] = Config{Model: "ok"}; return nil }); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	p, e := s.Read()
	if e != nil || len(p.Configs) != 3 || p.Confirm != "risky" {
		t.Fatal(p, e)
	}
	if s.Update(func(p *Preferences) error { p.Configs["cohere"] = Config{BaseURL: "https://other.invalid"}; return nil }) == nil {
		t.Fatal("fixed endpoint changed")
	}
	data, _ := os.ReadFile(filepath.Clean(s.path))
	if len(data) == 0 {
		t.Fatal("missing preferences")
	}
}
func TestKeys(t *testing.T) {
	k := NewKeys()
	var saved string
	offline := false
	k.backend = keyBackend{get: func(string, string) (string, error) {
		if saved == "" {
			return "", keyring.ErrNotFound
		}
		return saved, nil
	}, set: func(_, _, v string) error {
		if offline {
			return errors.New("unavailable")
		}
		saved = v
		return nil
	}, del: func(string, string) error { saved = ""; return nil }}
	for _, want := range []string{"persistent", "session"} {
		ok, e := k.Set("cohere", want)
		if ok == offline || e != nil {
			t.Fatal(ok, e)
		}
		if got, _ := k.Lookup("cohere"); got != want {
			t.Fatal("wrong key")
		}
		offline = true
	}
	if e := k.Remove("cohere"); e != nil {
		t.Fatal(e)
	}
	if v, _ := k.Lookup("cohere"); v != "" {
		t.Fatal("key retained")
	}
}
