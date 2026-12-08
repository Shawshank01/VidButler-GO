// Package settings persists validated preferences separately from credentials.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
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
}

func KnownProvider(s string) bool {
	return slices.Contains([]string{"cohere", "gemini", "vertex-ai", "xai", "ollama", "openai-compatible"}, s)
}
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
		if e != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return &ContextError{Field: "proxy", Message: "invalid proxy address"}
		}
	}
	for id, c := range p.Configs {
		if !KnownProvider(id) || (c.Model != "" && !model.MatchString(c.Model)) {
			return errors.New("invalid provider model")
		}
		if c.BaseURL != "" {
			u, e := url.Parse(c.BaseURL)
			if (id != "ollama" && id != "openai-compatible") || e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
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
	return nil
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
	mu   sync.Mutex
	path string
}

func New(profile string) *Store { return &Store{path: filepath.Join(profile, "user-settings.json")} }
func (s *Store) read() (Preferences, error) {
	p := defaults()
	data, e := os.ReadFile(s.path)
	if errors.Is(e, os.ErrNotExist) {
		return p, nil
	}
	if e != nil {
		return Preferences{}, e
	}
	// Profiles written before AI mode existed should reopen in Classic.
	p.Mode = "classic"
	if e = json.Unmarshal(data, &p); e != nil {
		return Preferences{}, fmt.Errorf("read settings: %w", e)
	}
	if p.SubtitlePosition == "" {
		p.SubtitlePosition = "bottom"
	}
	if p.Configs == nil {
		p.Configs = map[string]Config{}
	}
	return p, p.Validate()
}
func (s *Store) Read() (Preferences, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.read() }

// Update serializes read/modify/write and publishes only fully written preferences.
func (s *Store) Update(change func(*Preferences) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
