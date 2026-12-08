package settings

import (
	"encoding/json"
	"strings"
)

func EditableBaseURL(id string) bool { return id == "ollama" || id == "openai-compatible" }

func (p Preferences) ProxyURL() string {
	address := strings.TrimSpace(p.ProxyAddress)
	if !p.ProxyEnabled || address == "" {
		return ""
	}
	return p.ProxyType + "://" + strings.TrimSuffix(address, "/") + "/"
}

// EffectiveConfig replaces omitted options with the values used by the provider.
func EffectiveConfig(id string, c Config) Config {
	if id == "gemini" || id == "vertex-ai" {
		if c.Thinking == "" {
			c.Thinking = "low"
		}
	}
	if id == "xai" && c.Reasoning == "" {
		c.Reasoning = "none"
	}
	return c
}

func decodeField(raw json.RawMessage, dst any) bool {
	return len(raw) != 0 && string(raw) != "null" && json.Unmarshal(raw, dst) == nil
}

// ApplyClassic independently accepts valid fields from an untrusted settings update.
func (p *Preferences) ApplyClassic(updates map[string]json.RawMessage, acceptFolder func(string) bool) {
	fields := map[string]*string{
		"browser": &p.Browser, "downloadFolder": &p.Folder, "subtitlePosition": &p.SubtitlePosition,
		"proxyType": &p.ProxyType, "proxyAddress": &p.ProxyAddress, "uiLanguage": &p.Language,
	}
	for key, dst := range fields {
		var value string
		if !decodeField(updates[key], &value) || len(value) > 2048 {
			continue
		}
		value = strings.TrimSpace(value)
		if key == "downloadFolder" && value != "" && acceptFolder != nil && !acceptFolder(value) {
			continue
		}
		if key == "subtitlePosition" && value == "" {
			continue
		}
		old := *dst
		*dst = value
		if p.Validate() != nil {
			*dst = old
		}
	}
	decodeField(updates["proxyEnabled"], &p.ProxyEnabled)
}
