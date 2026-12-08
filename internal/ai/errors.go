package ai

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

type SettingsError struct{ Message string }

func (e *SettingsError) Error() string { return e.Message }

// ProviderHTTPError preserves the HTTP status without exposing the response body.
type ProviderHTTPError struct {
	Status       int
	invalidKey   bool
	contextLimit bool
}

var contextLimitMessage = regexp.MustCompile(`(?i)context_length_exceeded|maximum context length|context (?:window|length|size).{0,80}(?:exceed|too (?:long|large))|(?:prompt|input) (?:is )?too long|too many (?:input|prompt) tokens`)

func isContextLimit(err error) bool {
	var provider *ProviderHTTPError
	return errors.As(err, &provider) && provider.contextLimit
}

func (e *ProviderHTTPError) Kind() string {
	switch {
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden || e.invalidKey:
		return "auth"
	case e.Status == http.StatusNotFound:
		return "not_found"
	case e.Status == http.StatusTooManyRequests:
		return "rate_limit"
	default:
		return "error"
	}
}

func (e *ProviderHTTPError) Error() string {
	switch e.Kind() {
	case "auth":
		return fmt.Sprintf("The provider denied access (HTTP %d). Check your API key and permissions in AI Settings.", e.Status)
	case "not_found":
		return "The provider could not find the model or endpoint (HTTP 404). Check the model and server address in AI Settings."
	case "rate_limit":
		return "The provider’s rate limit or quota was reached (HTTP 429). Wait and retry or switch providers in AI Settings."
	default:
		return fmt.Sprintf("provider HTTP %d", e.Status)
	}
}
