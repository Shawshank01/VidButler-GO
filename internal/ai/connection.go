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

// TestConnection performs a metadata or countTokens request without generating a chat response.
func (c *Client) TestConnection(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var target string
	method := "GET"
	body := ""
	switch c.id {
	case "cohere":
		target = "https://api.cohere.com/v1/models/" + url.PathEscape(c.model)
	case "vertex-ai":
		target = strings.Split(c.endpoint, ":streamGenerateContent")[0] + ":countTokens"
		method = "POST"
		body = `{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}`
	case "gemini":
		target = strings.TrimSuffix(c.endpoint, "/interactions") + "/models/" + url.PathEscape(c.model)
	case "ollama":
		target = strings.TrimSuffix(c.endpoint, "/api/chat") + "/api/tags"
	default:
		target = strings.TrimSuffix(strings.TrimSuffix(c.endpoint, "/responses"), "/chat/completions") + "/models"
	}
	req, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		return errors.New("invalid provider URL")
	}
	c.authorize(req)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("provider connection failed")
	}
	defer res.Body.Close()
	if res.StatusCode == 404 && (c.id == "openai-compatible" || c.id == "xai") {
		return nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("provider HTTP %d", res.StatusCode)
	}
	var v object
	if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v) != nil {
		return invalid
	}
	switch c.id {
	case "cohere":
		for _, ep := range list(v["endpoints"]) {
			if ep == "chat" {
				return nil
			}
		}
		return errors.New("model does not support chat")
	case "ollama":
		for _, m := range list(v["models"]) {
			n := str(obj(m)["name"])
			if n == c.model || n == c.model+":latest" {
				return nil
			}
		}
		return errors.New("model is not installed")
	case "vertex-ai":
		if _, ok := v["totalTokens"].(float64); !ok {
			return invalid
		}
	case "openai-compatible", "xai":
		models := list(v["data"])
		for _, m := range models {
			if obj(m)["id"] == c.model {
				return nil
			}
		}
		if len(models) > 0 {
			return errors.New("model is absent from server's list")
		}
	}
	return nil
}
