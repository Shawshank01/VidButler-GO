package ai

import "github.com/Shawshank01/VidButler-GO/internal/settings"

func TranscriptLimitKey(id string, c settings.Config) string {
	server := settings.TranscriptLimitServer(id, ServerAddress(id, c))
	return id + "\n" + server + "\n" + first(c.Model, endpoints[id].model)
}

func ProviderView(id string, c settings.Config, hasKey bool) map[string]any {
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
	return map[string]any{"label": labels[id], "model": first(c.Model, ep.model), "defaultModel": ep.model, "baseUrl": base, "defaultBaseUrl": defaultBase, "editableBaseUrl": local, "needsApiKey": !local, "supportsThinkingLevel": google, "supportsReasoningEffort": id == "xai", "thinkingLevel": thinking, "reasoningEffort": reasoning, "hasApiKey": hasKey}
}
