// Package backend composes VidButler's native services. The Wails bridge supplies
// the request owner's lifetime context; closing that window cancels the turn.
package backend

import (
	"context"
	"errors"
	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"path/filepath"
	"sync"
)

type Backend struct {
	Preferences *settings.Store
	Keys        *settings.Keys
	Media       *media.Runner
	mu          sync.Mutex
	agent       ai.Agent
	provider    string
	config      settings.Config
}

func New(profile, bundledTools string) *Backend {
	return &Backend{Preferences: settings.New(profile), Keys: settings.NewKeys(), Media: &media.Runner{ToolsDir: bundledTools, CacheDir: filepath.Join(profile, "tool-data")}}
}

// Send accepts user text only. Paths, network settings, and confirmation policy are loaded locally.
func (b *Backend) Send(ctx context.Context, text string, confirm ai.Confirm, delta func(string)) (string, error) {
	if !b.mu.TryLock() {
		return "", errors.New("chat is busy")
	}
	defer b.mu.Unlock()
	p, e := b.Preferences.Read()
	if e != nil {
		return "", e
	}
	cfg := p.Configs[p.Provider]
	if b.provider != p.Provider || b.config != cfg {
		b.agent.Reset()
		b.provider = p.Provider
		b.config = cfg
	}
	var secret string
	if p.Provider != "ollama" {
		secret, e = b.Keys.Lookup(p.Provider)
		if e != nil {
			return "", e
		}
	}
	client, e := ai.NewClient(p.Provider, cfg, secret)
	if e != nil {
		return "", e
	}
	c := media.Context{Folder: p.Folder, Browser: p.Browser}
	if p.ProxyEnabled {
		if p.ProxyAddress == "" {
			return "", errors.New("set the proxy address")
		}
		c.Proxy = p.ProxyType + "://" + p.ProxyAddress
	}
	return b.agent.Turn(ctx, client, client.TurnTools(b.Media, c), text, p.Confirm, confirm, delta)
}
func (b *Backend) Reset() { b.mu.Lock(); defer b.mu.Unlock(); b.agent.Reset() }
