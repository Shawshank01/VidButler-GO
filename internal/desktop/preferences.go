package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/logging"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func (d *Desktop) changeProfile(change func() error) error {
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	d.mu.Lock()
	deleted := d.clearWebData
	d.mu.Unlock()
	if deleted {
		return settings.ErrDeleted
	}
	return change()
}

func (d *Desktop) ChooseFolder(ctx context.Context) (string, error) {
	w, e := window(ctx)
	if e != nil {
		return "", e
	}
	dir, e := d.chooseDownloadFolder(w)
	if e == nil && dir != "" {
		e = d.changeProfile(func() error {
			return d.core.Preferences.Update(func(p *settings.Preferences) error { p.Folder = dir; return nil })
		})
	}
	return dir, e
}

func (d *Desktop) ClassicSettings() (ClassicPreferences, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return ClassicPreferences{}, e
	}
	return ClassicPreferences{
		Browser: p.Browser, DownloadFolder: p.Folder, InitialDownloadFolder: initialDownloadFolder(p),
		SubtitlePosition: p.SubtitlePosition, ProxyEnabled: p.ProxyEnabled, ProxyType: p.ProxyType, ProxyAddress: p.ProxyAddress,
		UILanguage: p.Language, SystemLanguage: systemLanguage(),
	}, nil
}

func (d *Desktop) SaveClassic(changes map[string]json.RawMessage) (ClassicPreferences, error) {
	e := d.changeProfile(func() error {
		return d.core.Preferences.Update(func(p *settings.Preferences) error {
			if raw, supplied := changes["downloadFolder"]; supplied {
				var folder *string
				if json.Unmarshal(raw, &folder) != nil || folder == nil || *folder != p.Folder {
					return errors.New("choose the folder using the native picker")
				}
			}
			p.ApplyClassic(changes)
			return nil
		})
	})
	if e != nil {
		return ClassicPreferences{}, e
	}
	return d.ClassicSettings()
}

func (d *Desktop) AISettings() (AISettingsSnapshot, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return AISettingsSnapshot{}, e
	}
	providers := map[string]ai.ProviderSnapshot{}
	secure := true
	for _, id := range strings.Fields("cohere gemini vertex-ai xai ollama openai-compatible") {
		hasKey, keySecure := d.core.Keys.Status(id)
		secure = secure && keySecure
		providers[id] = ai.ProviderView(id, p.Configs[id], hasKey)
	}
	return AISettingsSnapshot{
		Mode: p.Mode, Provider: p.Provider, ConfirmMode: p.Confirm, Providers: providers,
		KeyStorageSecure: secure, TranscriptLimits: p.TranscriptLimits,
	}, nil
}

type ProviderUpdate struct {
	Type                 string  `json:"type"`
	Model                *string `json:"model,omitempty"`
	BaseURL              *string `json:"baseUrl,omitempty"`
	Thinking             *string `json:"thinkingLevel,omitempty"`
	Reasoning            *string `json:"reasoningEffort,omitempty"`
	TranscriptInputChars *int    `json:"transcriptInputChars,omitempty"`
}

func (update ProviderUpdate) merge(config settings.Config) settings.Config {
	for target, value := range map[*string]*string{
		&config.Model: update.Model, &config.BaseURL: update.BaseURL,
		&config.Thinking: update.Thinking, &config.Reasoning: update.Reasoning,
	} {
		if value != nil {
			*target = strings.TrimSpace(*value)
		}
	}
	if update.Type == "gemini" {
		config.BaseURL = ""
	}
	return config
}

type AIUpdate struct {
	Mode          string          `json:"mode"`
	Provider      string          `json:"provider"`
	Confirm       string          `json:"confirmMode"`
	Config        *ProviderUpdate `json:"providerConfig"`
	HistoryMode   string          `json:"historyMode"`
	HistoryTarget string          `json:"historyTarget"`
}

func (d *Desktop) SaveAI(change AIUpdate) (AISettingsSnapshot, error) {
	update := func(p *settings.Preferences) error {
		if change.Mode != "" {
			p.Mode = change.Mode
		}
		if change.Provider != "" {
			p.Provider = change.Provider
		}
		if change.Confirm != "" {
			p.Confirm = change.Confirm
		}
		if cfg := change.Config; cfg != nil {
			merged := cfg.merge(p.Configs[cfg.Type])
			p.Configs[cfg.Type] = merged
			if limit := cfg.TranscriptInputChars; limit != nil {
				p.SetTranscriptLimit(ai.TranscriptLimitKey(cfg.Type, merged), *limit)
			}
		}
		return nil
	}
	e := d.changeProfile(func() error {
		if change.Provider != "" || change.Config != nil || change.HistoryMode != "" {
			return d.core.UpdateAI(update, change.HistoryMode, change.HistoryTarget)
		}
		return d.core.Preferences.Update(update)
	})
	if e != nil {
		var choice *backend.HistoryChoiceRequired
		if errors.As(e, &choice) {
			return AISettingsSnapshot{HistoryTarget: choice.Target, HistoryServer: choice.Server}, nil
		}
		return AISettingsSnapshot{}, e
	}
	return d.AISettings()
}

func (d *Desktop) SaveKey(id, key string) (bool, error) {
	var persisted bool
	err := d.changeProfile(func() error {
		var err error
		persisted, err = d.core.Keys.Set(id, key)
		return err
	})
	return persisted, err
}

func (d *Desktop) RemoveKey(id string) error {
	return d.changeProfile(func() error { return d.core.Keys.Remove(id) })
}

type Connection struct {
	ProviderUpdate
	APIKey string `json:"apiKey"`
}

func (d *Desktop) TestConnection(ctx context.Context, o Connection) (string, error) {
	o.APIKey = strings.TrimSpace(o.APIKey)
	if o.APIKey == "" && o.Type != "ollama" {
		var e error
		o.APIKey, e = d.core.Keys.Lookup(o.Type)
		if e != nil {
			return "", e
		}
	}
	saved, e := d.core.Preferences.Read()
	if e != nil {
		return "", e
	}
	p, e := ai.NewClient(o.Type, o.merge(saved.Configs[o.Type]), o.APIKey)
	if e != nil {
		return "", e
	}
	secrets := append(d.core.Keys.Secrets(), o.APIKey)
	message, e := p.TestConnection(ctx)
	if e != nil {
		return "", errors.New(logging.RedactSecrets(e.Error(), secrets...))
	}
	return logging.RedactSecrets(message, secrets...), nil
}
