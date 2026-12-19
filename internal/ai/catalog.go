package ai

import "github.com/Shawshank01/VidButler-GO/internal/settings"

func TranscriptLimitKey(id string, c settings.Config) string {
	server := settings.TranscriptLimitServer(id, ServerAddress(id, c))
	return id + "\n" + server + "\n" + first(c.Model, endpoints[id].model)
}

type ProviderSnapshot struct {
	Label                   string `json:"label"`
	Model                   string `json:"model"`
	DefaultModel            string `json:"defaultModel"`
	BaseURL                 string `json:"baseUrl"`
	DefaultBaseURL          string `json:"defaultBaseUrl"`
	EditableBaseURL         bool   `json:"editableBaseUrl"`
	NeedsAPIKey             bool   `json:"needsApiKey"`
	SupportsThinkingLevel   bool   `json:"supportsThinkingLevel"`
	SupportsReasoningEffort bool   `json:"supportsReasoningEffort"`
	ThinkingLevel           string `json:"thinkingLevel"`
	ReasoningEffort         string `json:"reasoningEffort"`
	HasAPIKey               bool   `json:"hasApiKey"`
}

func ProviderView(id string, c settings.Config, hasKey bool) ProviderSnapshot {
	ep := endpoints[id]
	local := settings.EditableBaseURL(id)
	google := id == "gemini" || id == "vertex-ai"
	labels := map[string]string{"cohere": "Cohere", "gemini": "Google Gemini", "vertex-ai": "Google Vertex AI Express", "xai": "xAI Grok", "ollama": "Ollama (local)", "openai-compatible": "OpenAI-compatible"}
	thinking, reasoning := "", ""
	if google {
		thinking = first(c.Thinking, "low")
	}
	if id == "xai" {
		reasoning = first(c.Reasoning, "none")
	}
	base := settings.TranscriptLimitServer(id, providerBase(id, c))
	defaultBase := settings.TranscriptLimitServer(id, ep.base)
	return ProviderSnapshot{
		Label: labels[id], Model: first(c.Model, ep.model), DefaultModel: ep.model,
		BaseURL: base, DefaultBaseURL: defaultBase, EditableBaseURL: local,
		NeedsAPIKey: !local, HasAPIKey: hasKey, SupportsThinkingLevel: google, SupportsReasoningEffort: id == "xai",
		ThinkingLevel: thinking, ReasoningEffort: reasoning,
	}
}
