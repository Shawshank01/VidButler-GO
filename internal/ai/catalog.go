package ai

import "github.com/Shawshank01/VidButler-GO/internal/settings"

func TranscriptLimitKey(id string, c settings.Config) string {
	return id + "\n" + ServerAddress(id, c) + "\n" + first(c.Model, endpoints[id].model)
}

func ProviderView(id string, c settings.Config, hasKey bool) map[string]any {
	ep := endpoints[id]
	local := id == "ollama" || id == "openai-compatible"
	google := id == "gemini" || id == "vertex-ai"
	labels := map[string]string{"cohere": "Cohere", "gemini": "Google Gemini", "vertex-ai": "Google Vertex AI Express", "xai": "xAI Grok", "ollama": "Ollama (local)", "openai-compatible": "OpenAI-compatible"}
	thinking, reasoning := "", ""
	if google {
		thinking = first(c.Thinking, "low")
	}
	if id == "xai" {
		reasoning = first(c.Reasoning, "none")
	}
	return map[string]any{"label": labels[id], "model": first(c.Model, ep.model), "defaultModel": ep.model, "baseUrl": first(c.BaseURL, ep.base), "defaultBaseUrl": ep.base, "editableBaseUrl": local, "needsApiKey": !local, "supportsThinkingLevel": google, "supportsReasoningEffort": id == "xai", "thinkingLevel": thinking, "reasoningEffort": reasoning, "hasApiKey": hasKey}
}
