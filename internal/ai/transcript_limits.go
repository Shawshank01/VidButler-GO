package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func (c *Client) transcriptBudget(ctx context.Context, request string) int {
	switch c.id {
	case "openai-compatible":
		return 3000
	case "ollama":
		// The loaded context reflects server configuration and may be smaller
		// than the model's advertised maximum.
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		base := strings.TrimSuffix(c.endpoint, "/api/chat")
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/ps", nil)
		if err != nil {
			return 3000
		}
		res, err := c.http.Do(req)
		if err != nil {
			return 3000
		}
		defer res.Body.Close()
		var running struct {
			Models []struct {
				Name, Model   string
				ContextLength int `json:"context_length"`
			}
		}
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&running) != nil {
			return 3000
		}
		for _, model := range running.Models {
			name := strings.TrimSuffix(first(model.Name, model.Model), ":latest")
			if name == strings.TrimSuffix(c.model, ":latest") && model.ContextLength > 0 {
				// Allow space for instructions and the reply, account for the user
				// question, and estimate transcript input at two characters per token.
				available := 2*(min(model.ContextLength, 100000)-2048) - len(request)
				return min(settings.MaxTranscriptInputChars, max(settings.MinTranscriptInputChars, available))
			}
		}
		return 3000
	default:
		return settings.MaxTranscriptInputChars
	}
}
