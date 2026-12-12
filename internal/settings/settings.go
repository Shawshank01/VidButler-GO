// Package settings persists validated preferences separately from credentials.
package settings

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

type Config struct {
	Model     string `json:"model,omitempty"`
	BaseURL   string `json:"baseUrl,omitempty"`
	Thinking  string `json:"thinkingLevel,omitempty"`
	Reasoning string `json:"reasoningEffort,omitempty"`
}

const MinTranscriptInputChars = 1000
const MaxTranscriptInputChars = 60000

type WindowSize struct {
	Maximised bool `json:"maximised,omitempty"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
}

func (s WindowSize) Valid() bool {
	return s.Width > 0 && s.Width <= math.MaxInt16 && s.Height > 0 && s.Height <= math.MaxInt16
}

type Preferences struct {
	Folder           string            `json:"downloadFolder,omitempty"`
	FolderPrompted   bool              `json:"firstRunFolderPrompted,omitempty"`
	Browser          string            `json:"browser,omitempty"`
	SubtitlePosition string            `json:"subtitlePosition,omitempty"`
	ProxyEnabled     bool              `json:"proxyEnabled"`
	ProxyType        string            `json:"proxyType"`
	ProxyAddress     string            `json:"proxyAddress,omitempty"`
	Language         string            `json:"uiLanguage"`
	Mode             string            `json:"aiMode"`
	Provider         string            `json:"aiProvider"`
	Confirm          string            `json:"aiConfirmMode"`
	Configs          map[string]Config `json:"aiProviderConfigs"`
	TranscriptLimits map[string]int    `json:"aiTranscriptLimits,omitempty"`
	WindowSize       *WindowSize       `json:"windowSize,omitempty"`
}

var providerIDs = [...]string{"cohere", "gemini", "vertex-ai", "xai", "ollama", "openai-compatible"}

func KnownProvider(s string) bool { return slices.Contains(providerIDs[:], s) }
func defaults() Preferences {
	return Preferences{Mode: "ai", Provider: "cohere", Confirm: "risky", ProxyType: "socks5", Language: "auto", SubtitlePosition: "bottom", Configs: map[string]Config{}}
}

var model = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}$")

type ContextError struct{ Field, Message string }

func (e *ContextError) Error() string { return e.Message }

func (p Preferences) Validate() error {
	if !KnownProvider(p.Provider) || !slices.Contains([]string{"ai", "classic"}, p.Mode) || !slices.Contains([]string{"always", "risky", "never"}, p.Confirm) {
		return errors.New("invalid AI preferences")
	}
	if !slices.Contains([]string{"", "chrome", "brave", "firefox", "safari"}, p.Browser) {
		return &ContextError{Field: "browser", Message: "invalid media preferences"}
	}
	if !slices.Contains([]string{"", "bottom", "top"}, p.SubtitlePosition) {
		return errors.New("invalid media preferences")
	}
	if !slices.Contains([]string{"http", "socks5"}, p.ProxyType) {
		return &ContextError{Field: "proxy", Message: "invalid media preferences"}
	}
	if p.Folder != "" && (!filepath.IsAbs(p.Folder) || strings.ContainsRune(p.Folder, 0)) {
		return &ContextError{Field: "folder", Message: "invalid download folder"}
	}
	if !slices.Contains(strings.Fields("auto en de es fr it nl pl pt zh-Hans zh-Hant ja ru uk"), p.Language) {
		return errors.New("invalid language")
	}
	if p.ProxyAddress != "" {
		u, e := url.Parse(p.ProxyType + "://" + p.ProxyAddress)
		if e != nil || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(p.ProxyAddress, "#") {
			return &ContextError{Field: "proxy", Message: "invalid proxy address"}
		}
	}
	for id, c := range p.Configs {
		if !KnownProvider(id) || (c.Model != "" && !model.MatchString(c.Model)) {
			return errors.New("invalid provider model")
		}
		if c.BaseURL != "" && id != "gemini" {
			u, e := url.Parse(c.BaseURL)
			if !EditableBaseURL(id) || e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(c.BaseURL, "\x00\r\n\t") {
				return errors.New("invalid provider endpoint")
			}
		}
		if c.Thinking != "" && ((id != "gemini" && id != "vertex-ai") || !slices.Contains([]string{"low", "medium", "high"}, c.Thinking)) {
			return errors.New("invalid thinking level")
		}
		if c.Reasoning != "" && (id != "xai" || !slices.Contains([]string{"none", "low", "medium", "high", "xhigh"}, c.Reasoning)) {
			return errors.New("invalid reasoning effort")
		}
	}
	for _, limit := range p.TranscriptLimits {
		if limit < MinTranscriptInputChars || limit > MaxTranscriptInputChars {
			return errors.New("transcript batch size must be from 1000 to 60000 characters")
		}
	}
	if p.WindowSize != nil && !p.WindowSize.Valid() {
		return errors.New("invalid window size")
	}
	return nil
}

// TranscriptLimitServer returns the server identifier shared with Electron profiles.
func TranscriptLimitServer(provider, server string) string {
	switch provider {
	case "gemini":
		return ""
	case "cohere":
		return "https://api.cohere.com/v2"
	default:
		return server
	}
}

func normalizeTranscriptLimitKey(key string) string {
	provider, rest, _ := strings.Cut(key, "\n")
	server, model, ok := strings.Cut(rest, "\n")
	if ok && (provider == "gemini" && server == "https://generativelanguage.googleapis.com/v1beta" ||
		provider == "cohere" && server == "https://api.cohere.com") {
		return provider + "\n" + TranscriptLimitServer(provider, server) + "\n" + model
	}
	return key
}

// SetTranscriptLimit stores an override or restores automatic sizing for this model.
func (p *Preferences) SetTranscriptLimit(key string, limit int) {
	if limit == 0 {
		delete(p.TranscriptLimits, key)
		return
	}
	if p.TranscriptLimits == nil {
		p.TranscriptLimits = make(map[string]int)
	}
	p.TranscriptLimits[key] = limit
}

type Store struct {
	mu      sync.Mutex
	path    string
	deleted bool
}

var ErrDeleted = errors.New("local data has been deleted")

func New(profile string) *Store { return &Store{path: filepath.Join(profile, "user-settings.json")} }
func (s *Store) read() (Preferences, error) {
	p := defaults()
	data, e := os.ReadFile(s.path)
	if errors.Is(e, os.ErrNotExist) {
		return p, nil
	}
	// Profiles written before AI mode existed should reopen in Classic.
	p.Mode = "classic"
	if e != nil {
		slog.Warn("Could not read settings; using defaults")
		return p, nil
	}
	var saved map[string]json.RawMessage
	if json.Unmarshal(data, &saved) != nil || saved == nil {
		slog.Warn("Ignoring invalid settings file")
		return p, nil
	}
	var folder string
	if decodeField(saved["downloadFolder"], &folder) && len(folder) <= 2048 {
		folder = strings.TrimSpace(folder)
		if filepath.IsAbs(folder) && !strings.ContainsRune(folder, 0) {
			p.Folder = folder
		}
	}
	p.ApplyClassic(saved)
	var size WindowSize
	if decodeField(saved["windowSize"], &size) && size.Valid() {
		p.WindowSize = &size
	}
	for key, dst := range map[string]*string{"aiMode": &p.Mode, "aiProvider": &p.Provider, "aiConfirmMode": &p.Confirm} {
		var value string
		if decodeField(saved[key], &value) {
			old := *dst
			*dst = value
			if p.Validate() != nil {
				*dst = old
			}
		}
	}
	decodeField(saved["firstRunFolderPrompted"], &p.FolderPrompted)
	var providers map[string]json.RawMessage
	if decodeField(saved["aiProviderConfigs"], &providers) {
		for id, raw := range providers {
			var fields map[string]json.RawMessage
			if !KnownProvider(id) || !decodeField(raw, &fields) {
				continue
			}
			var cfg Config
			for key, dst := range map[string]*string{"model": &cfg.Model, "baseUrl": &cfg.BaseURL, "thinkingLevel": &cfg.Thinking, "reasoningEffort": &cfg.Reasoning} {
				if key == "baseUrl" && !EditableBaseURL(id) {
					continue
				}
				if decodeField(fields[key], dst) {
					*dst = strings.TrimSpace(*dst)
					p.Configs[id] = cfg
					if p.Validate() != nil {
						*dst = ""
						p.Configs[id] = cfg
					}
				}
			}
		}
	}
	var limits map[string]json.RawMessage
	if decodeField(saved["aiTranscriptLimits"], &limits) {
		for key, raw := range limits {
			var limit int
			if decodeField(raw, &limit) && limit >= MinTranscriptInputChars && limit <= MaxTranscriptInputChars {
				canonical := normalizeTranscriptLimitKey(key)
				// If both forms exist, keep the value already saved under the shared key.
				if _, exists := p.TranscriptLimits[canonical]; !exists || key == canonical {
					p.SetTranscriptLimit(canonical, limit)
				}
			}
		}
	}
	return p, nil
}

func (s *Store) Read() (Preferences, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.read() }

// Delete removes the preferences and prevents this instance from recreating them during shutdown.
func (s *Store) Delete() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.deleted = true
	return nil
}

// Update serializes read/modify/write and publishes only fully written preferences.
func (s *Store) Update(change func(*Preferences) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleted {
		return ErrDeleted
	}
	p, e := s.read()
	if e != nil {
		return e
	}
	if e = change(&p); e != nil {
		return e
	}
	if e = p.Validate(); e != nil {
		return e
	}
	dir := filepath.Dir(s.path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(p)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), s.path)
}
