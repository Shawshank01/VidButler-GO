package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (c *Client) authorize(req *http.Request) {
	if c.key == "" {
		return
	}
	switch c.id {
	case "gemini", "vertex-ai":
		req.Header.Set("x-goog-api-key", c.key)
	case "ollama":
	default:
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
}

// TestConnection reports what a metadata or countTokens request verified.
func (c *Client) TestConnection(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var target string
	method := "GET"
	body := ""
	switch c.id {
	case "cohere":
		target = "https://api.cohere.com/v1/models/" + url.PathEscape(c.model)
	case "vertex-ai":
		target = endpointPath(strings.Split(c.endpoint, "?")[0], ":streamGenerateContent", ":countTokens")
		method = "POST"
		body = `{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}`
	case "gemini":
		target = endpointPath(c.endpoint, "/interactions", "/models/"+url.PathEscape(c.model))
	case "ollama":
		target = endpointPath(c.endpoint, "/api/chat", "/api/tags")
	default:
		target = endpointPath(c.endpoint, endpoints[c.id].path, "/models")
	}
	req, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		return "", errors.New("invalid provider URL")
	}
	c.authorize(req)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errProviderConnection
	}
	defer res.Body.Close()
	unverified := fmt.Sprintf("Server reachable. Model %q could not be verified.", c.model)
	if res.StatusCode == 404 && (c.id == "openai-compatible" || c.id == "xai") {
		return unverified, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		failure, body := providerHTTPFailure(res)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		_, failure.retryAfter, _, _, failure.quotaHint = resolveRetryPlan(res.StatusCode, res.Header.Get("Retry-After"), body, 0, c.retryBaseDelay)
		return "", &failure
	}
	var v object
	if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v) != nil {
		return "", invalid
	}
	switch c.id {
	case "cohere":
		for _, ep := range list(v["endpoints"]) {
			if ep == "chat" {
				return fmt.Sprintf("Connected to Cohere. Model %q supports chat.", c.model), nil
			}
		}
		return "", fmt.Errorf("model %q does not support Cohere chat", c.model)
	case "gemini":
		return fmt.Sprintf("Connected to Gemini using %s.", c.model), nil
	case "ollama":
		for _, m := range list(v["models"]) {
			n := str(obj(m)["name"])
			if n == c.model || n == c.model+":latest" {
				return fmt.Sprintf("Connected to Ollama. Model %q is available.", c.model), nil
			}
		}
		return "", fmt.Errorf("model %q is not installed on the running Ollama server", c.model)
	case "vertex-ai":
		if _, ok := v["totalTokens"].(float64); !ok {
			return "", invalid
		}
		return fmt.Sprintf("Connected to Vertex AI Express using %s.", c.model), nil
	case "openai-compatible", "xai":
		models := list(v["data"])
		for _, m := range models {
			if obj(m)["id"] == c.model {
				return fmt.Sprintf("Model %q is available.", c.model), nil
			}
		}
		if len(models) > 0 {
			return "", fmt.Errorf("server reachable, but model %q is absent from its model list", c.model)
		}
		return unverified, nil
	}
	return "", errors.New("unsupported provider")
}
