// Package backend composes VidButler's native services. The Wails bridge supplies
// the request owner's lifetime context; closing that window cancels the turn.
package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/logging"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

type Backend struct {
	Preferences *settings.Store
	Keys        *settings.Keys
	Media       *media.Runner
	mu          sync.Mutex
	agent       ai.Agent
	provider    string
	server      string
	config      settings.Config
}

type HistoryChoiceRequired struct {
	Target string
	Server string
}

func (*HistoryChoiceRequired) Error() string {
	return "Open AI Settings and choose whether to continue this chat on the new provider or start fresh."
}

func historyChoice(provider string, cfg settings.Config) *HistoryChoiceRequired {
	return &HistoryChoiceRequired{Target: provider + "\n" + ai.ServerIdentity(provider, cfg), Server: ai.ServerAddress(provider, cfg)}
}

func New(profile, bundledTools string) *Backend {
	return &Backend{Preferences: settings.New(profile), Keys: settings.NewKeys(), Media: &media.Runner{ToolsDir: bundledTools, CacheDir: filepath.Join(profile, "tool-data")}}
}

type redactedChatError struct {
	cause   error
	message string
}

func (e *redactedChatError) Error() string { return e.message }
func (e *redactedChatError) Unwrap() error { return e.cause }

// MediaContext uses the same saved media settings for Classic and AI operations.
func MediaContext(p settings.Preferences) media.Context {
	return media.Context{Folder: p.Folder, Browser: p.Browser, Proxy: p.ProxyURL()}
}

// Send accepts user text only. Paths, network settings, and confirmation policy are loaded locally.
func (b *Backend) Send(ctx context.Context, text string, confirm ai.Confirm, delta func(string)) (_ ai.TurnResult, err error) {
	if !b.mu.TryLock() {
		return ai.TurnResult{}, ai.ErrBusy
	}
	defer b.mu.Unlock()
	var secret string
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			// The key used for this request may have been replaced while it was running.
			secrets := append(b.Keys.Secrets(), secret)
			message := logging.RedactSecrets(err.Error(), secrets...)
			if message != err.Error() {
				err = &redactedChatError{cause: err, message: message}
			}
		}
	}()
	p, e := b.Preferences.Read()
	if e != nil {
		return ai.TurnResult{}, e
	}
	c := MediaContext(p)
	if c.Folder != "" {
		info, err := os.Stat(c.Folder)
		if err != nil || !info.IsDir() {
			return ai.TurnResult{}, &settings.ContextError{Field: "folder", Message: "The selected download folder does not exist. Choose a folder again."}
		}
	}
	cfg := settings.EffectiveConfig(p.Provider, p.Configs[p.Provider])
	server := ai.ServerIdentity(p.Provider, cfg)
	if b.agent.HasHistory() && (b.provider != p.Provider || b.server != server) {
		return ai.TurnResult{}, historyChoice(p.Provider, cfg)
	}
	if p.Provider != "ollama" {
		secret, e = b.Keys.Lookup(p.Provider)
		if e != nil {
			return ai.TurnResult{}, &ai.SettingsError{Message: "Could not read the provider’s API key. Check your credentials in AI Settings."}
		}
	}
	client, e := ai.NewClient(p.Provider, cfg, secret)
	if e != nil {
		return ai.TurnResult{}, e
	}
	if b.config != cfg || b.provider != p.Provider || b.server != server {
		b.agent.RestartSession()
		b.provider, b.server, b.config = p.Provider, server, cfg
	}
	client = client.WithMediaContext(c)
	limit := p.TranscriptLimits[ai.TranscriptLimitKey(p.Provider, cfg)]
	return b.agent.Turn(ctx, client, client.TurnTools(b.Media, c, text, limit), text, p.Confirm, confirm, delta)
}

// UpdateAI applies history choices only to the exact destination shown to the user.
func (b *Backend) UpdateAI(change func(*settings.Preferences) error, mode, target string) error {
	if mode != "" && mode != "continue" && mode != "fresh" {
		return errors.New("invalid chat history choice")
	}
	if !b.mu.TryLock() {
		return errors.New("stop the current request before saving provider settings")
	}
	defer b.mu.Unlock()
	hasHistory := b.agent.HasHistory()
	var provider, server string
	var cfg settings.Config
	err := b.Preferences.Update(func(p *settings.Preferences) error {
		if err := change(p); err != nil {
			return err
		}
		if err := p.Validate(); err != nil {
			return err
		}
		provider, cfg = p.Provider, settings.EffectiveConfig(p.Provider, p.Configs[p.Provider])
		server = ai.ServerIdentity(provider, cfg)
		choice := historyChoice(provider, cfg)
		if mode != "" && target != choice.Target || hasHistory && mode == "" && (provider != b.provider || server != b.server) {
			return choice
		}
		return nil
	})
	if err != nil {
		return err
	}
	if mode == "fresh" {
		b.agent.Reset()
	} else if b.config != cfg || b.provider != provider || b.server != server {
		b.agent.RestartSession()
	}
	b.provider, b.server, b.config = provider, server, cfg
	return nil
}

func (b *Backend) Reset() { b.mu.Lock(); defer b.mu.Unlock(); b.agent.Reset() }
