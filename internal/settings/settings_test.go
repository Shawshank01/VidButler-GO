package settings

import (
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/zalando/go-keyring"
)

func TestSubtitlePositionDefaultsToBottom(t *testing.T) {
	for _, tc := range []struct{ name, saved, want string }{
		{"first run", "", "bottom"},
		{"legacy missing preference", `{}`, "bottom"},
		{"legacy empty preference", `{"subtitlePosition":""}`, "bottom"},
		{"saved top", `{"subtitlePosition":"top"}`, "top"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := New(t.TempDir())
			if tc.saved != "" {
				if err := os.WriteFile(store.path, []byte(tc.saved), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p, err := store.Read()
			if err != nil || p.SubtitlePosition != tc.want {
				t.Fatal(p.SubtitlePosition, err)
			}
		})
	}
}

func TestWindowSizeSurvivesSettingsUpdates(t *testing.T) {
	store := New(t.TempDir())
	for _, value := range []string{"null", `{"width":960}`, `{"width":960,"height":"700"}`, `{"width":960,"height":-1}`, `{"width":99999,"height":700}`} {
		if err := os.WriteFile(store.path, []byte(`{"browser":"firefox","windowSize":`+value+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := store.Read()
		if err != nil || p.WindowSize != nil || p.Browser != "firefox" {
			t.Fatalf("read invalid window size %s: %+v, %v", value, p, err)
		}
	}
	want := WindowSize{Width: 960, Height: 700, Maximised: true}
	if err := store.Update(func(p *Preferences) error { p.WindowSize = &want; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(p *Preferences) error { p.Language = "ja"; return nil }); err != nil {
		t.Fatal(err)
	}
	p, err := store.Read()
	if err != nil || p.WindowSize == nil || *p.WindowSize != want || p.Language != "ja" {
		t.Fatalf("window size was not preserved: %+v, %v", p, err)
	}
	if err := store.Delete(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(p *Preferences) error { p.WindowSize = &want; return nil }); !errors.Is(err, ErrDeleted) {
		t.Fatalf("window size could be written after settings deletion: %v", err)
	}
	if _, err := os.Stat(store.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("settings file still exists: %v", err)
	}
}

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

func TestReadMigratesFixedProviderTranscriptLimits(t *testing.T) {
	store := New(t.TempDir())
	const profile = `{"aiTranscriptLimits":{
		"gemini\nhttps://generativelanguage.googleapis.com/v1beta\ngemini-fixture":12000,
		"cohere\nhttps://api.cohere.com\ncommand-fixture":13000,
		"cohere\nhttps://api.cohere.com\ncommand-another":15000,
		"cohere\nhttps://api.cohere.com/v2\ncommand-fixture":14000,
		"openai-compatible\nhttps://other.test/v1\nlarge":24000
	}}`
	if err := os.WriteFile(store.path, []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	const geminiKey = "gemini\n\ngemini-fixture"
	const cohereKey = "cohere\nhttps://api.cohere.com/v2\ncommand-fixture"
	want := map[string]int{
		geminiKey: 12000, cohereKey: 14000,
		"cohere\nhttps://api.cohere.com/v2\ncommand-another": 15000,
		"openai-compatible\nhttps://other.test/v1\nlarge":    24000,
	}
	p, err := store.Read()
	if err != nil || !maps.Equal(p.TranscriptLimits, want) {
		t.Fatal(p.TranscriptLimits, err)
	}
	if err := store.Update(func(p *Preferences) error {
		p.SetTranscriptLimit(geminiKey, 0)
		p.SetTranscriptLimit(cohereKey, 16000)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	delete(want, geminiKey)
	want[cohereKey] = 16000
	data, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved Preferences
	if err := json.Unmarshal(data, &saved); err != nil || !maps.Equal(saved.TranscriptLimits, want) {
		t.Fatal(saved.TranscriptLimits, err)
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

func TestKeysWithUnavailableKeyring(t *testing.T) {
	for name, unavailable := range map[string]error{
		"missing Secret Service": dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"},
		"missing bus socket":     &net.OpError{Op: "dial", Net: "unix", Err: syscall.ENOENT},
		"stale bus socket":       &net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED},
		"missing dbus-launch":    &exec.Error{Name: "dbus-launch", Err: exec.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			k := NewKeys()
			k.backend = keyBackend{
				get: func(_, _ string) (string, error) { return "", unavailable },
				set: func(_, _, _ string) error { return unavailable },
				del: func(_, _ string) error { return unavailable },
			}
			const provider = "openai-compatible"
			if key, err := k.Lookup(provider); key != "" || err != nil {
				t.Fatal("expected an empty lookup without a keyring", err)
			}
			if hasKey, secure := k.Status(provider); hasKey || secure {
				t.Fatal("expected settings to report an unavailable keyring")
			}
			if persisted, err := k.Set(provider, "session-key"); persisted || err != nil {
				t.Fatal("expected a session-only credential", persisted, err)
			}
			if key, err := k.Lookup(provider); key != "session-key" || err != nil {
				t.Fatal("expected the session credential", err)
			}
			if err := k.Remove(provider); err != nil {
				t.Fatal(err)
			}
			if hasKey, secure := k.Status(provider); hasKey || secure {
				t.Fatal("removal left a session credential")
			}
			if _, err := k.Set(provider, "session-key"); err != nil {
				t.Fatal(err)
			}
			if persisted, err := k.Set(provider, " "); persisted || err != nil {
				t.Fatal("expected a session-only clear", persisted, err)
			}
			if hasKey, secure := k.Status(provider); hasKey || secure {
				t.Fatal("clearing the key left a session credential")
			}
		})
	}
}

func TestRemovingKeyReportsPermissionFailure(t *testing.T) {
	k := NewKeys()
	k.backend.del = func(_, _ string) error {
		return dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}
	}
	if err := k.Remove("cohere"); err == nil {
		t.Fatal("reported success when the credential store denied deletion")
	}
}

func TestReadRecoversInvalidSettingsIndependently(t *testing.T) {
	store := New(t.TempDir())
	for _, raw := range []string{"{broken", "null", "[]"} {
		if err := os.WriteFile(store.path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := store.Read()
		if err != nil || p.Mode != "classic" || p.Provider != "cohere" {
			t.Fatal(p, err)
		}
		if data, err := os.ReadFile(store.path); err != nil || string(data) != raw {
			t.Fatal("reading invalid preferences modified the file", err)
		}
	}
	raw := `{"browser":"firefox","uiLanguage":17,"proxyEnabled":true,"proxyType":"http","proxyAddress":"server.test:8080/","aiProvider":"ollama","aiProviderConfigs":{"ollama":{"model":"demo","thinkingLevel":false},"gemini":{"baseUrl":"https://ignored.test","thinkingLevel":"medium"},"xai":42}}`
	if err := os.WriteFile(store.path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := store.Read()
	if err != nil || p.Browser != "firefox" || p.Language != "auto" || p.ProxyURL() != "http://server.test:8080/" ||
		p.Provider != "ollama" || p.Configs["ollama"].Model != "demo" || p.Configs["gemini"] != (Config{Thinking: "medium"}) {
		t.Fatal(p, err)
	}
	p.ProxyAddress = ""
	if p.ProxyURL() != "" {
		t.Fatal("enabled proxy with no address should be disabled")
	}
}

func TestSavingBlankKeyRemovesStoredAndSessionCredentials(t *testing.T) {
	var saved string
	k := NewKeys()
	k.backend = keyBackend{
		set: func(_, _, value string) error { saved = value; return nil },
		del: func(_, _ string) error { saved = ""; return nil },
		get: func(_, _ string) (string, error) { return saved, nil },
	}
	if ok, err := k.Set("gemini", " demo-key \n"); err != nil || !ok || saved != "demo-key" {
		t.Fatal(ok, err)
	}
	k.memory["gemini"] = "session-key"
	if _, err := k.Set("gemini", " \t\r\n "); err != nil {
		t.Fatal(err)
	}
	if hasKey, secure := k.Status("gemini"); hasKey || !secure {
		t.Fatal("credential was retained or the keyring was reported unavailable")
	}
}
