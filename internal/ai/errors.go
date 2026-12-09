package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type SettingsError struct{ Message string }

func (e *SettingsError) Error() string { return e.Message }

type classifiedError struct{ kind, message string }

func (e *classifiedError) Kind() string  { return e.kind }
func (e *classifiedError) Error() string { return e.message }

var (
	ErrBusy                   = &classifiedError{kind: "busy", message: "The assistant is still working on the previous request."}
	errProviderConnection     = &classifiedError{kind: "network", message: "Could not connect to the provider. Check the server address and try again."}
	errOllamaToolsUnsupported = &classifiedError{kind: "bad_request", message: "The Ollama model does not support tool calling."}
)

func ollamaToolsUnsupported(detail string) bool {
	return strings.Contains(strings.ToLower(detail), "does not support tools")
}

func ollamaToolsGuidance(model string) string {
	return fmt.Sprintf("The Ollama model %q does not support tool calling. Choose a model with tool support (for example qwen3 or llama3.1).", model)
}

// FailureKind identifies request errors that the UI can report or act on.
func FailureKind(err error) string {
	var classified interface{ Kind() string }
	var setting *SettingsError
	switch {
	case errors.As(err, &classified):
		return classified.Kind()
	case errors.As(err, &setting):
		return "settings"
	case errors.Is(err, context.DeadlineExceeded):
		return "network"
	default:
		return "unexpected"
	}
}

// ProviderHTTPError preserves the HTTP status and safe retry/quota metadata without exposing raw response bodies.
type ProviderHTTPError struct {
	Status       int
	invalidKey   bool
	contextLimit bool
	retryAfter   time.Duration
	quotaHint    string
	message      string
}

var (
	contextLimitMessage  = regexp.MustCompile(`(?i)context_length_exceeded|maximum context length|context (?:window|length|size).{0,80}(?:exceed|too (?:long|large))|(?:prompt|input) (?:is )?too long|too many (?:input|prompt) tokens`)
	googleDurationRegexp = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)\s*(ms|s)\s*$`)
	hardQuotaPattern     = regexp.MustCompile(`(?i)per[_\s-]?day|requestsperday|\brpd\b|limit[:=\s]+0|exceeded your current quota|billing|check your plan|\bquota\b`)
	transientRatePattern = regexp.MustCompile(`(?i)resource exhausted|try again later|rate[- ]?limit|too many requests|temporarily unavailable`)
	safeQuotaIDPattern   = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,120}$`)
)

type rateLimitBodyInfo struct {
	retryAfter    time.Duration
	hasRetryAfter bool
	transient     bool
	quotaHint     string
}

func parseGoogleRetryDelay(value string) (time.Duration, bool) {
	m := googleDurationRegexp.FindStringSubmatch(value)
	if len(m) != 3 {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0, false
	}
	ms := n
	if strings.EqualFold(m[2], "s") {
		ms *= 1000
	}
	if ms > float64((24*time.Hour)/time.Millisecond) {
		return 24 * time.Hour, true
	}
	return time.Duration(math.Ceil(ms)) * time.Millisecond, true
}

func parseRateLimitBody(data []byte) rateLimitBodyInfo {
	var info rateLimitBodyInfo
	if len(data) == 0 {
		return info
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		text := string(data)
		info.transient = !hardQuotaPattern.MatchString(text) && transientRatePattern.MatchString(text)
		return info
	}
	if items, ok := root.([]any); ok && len(items) > 0 {
		root = items[0]
	}
	body, _ := root.(map[string]any)
	errObj, _ := body["error"].(map[string]any)
	message, _ := body["message"].(string)
	if errStr, ok := body["error"].(string); ok {
		message = errStr
	} else if msg, ok := errObj["message"].(string); ok {
		message = msg
	}
	statusText, _ := errObj["status"].(string)

	var quotaIDs []string
	var hints []string
	if details, ok := errObj["details"].([]any); ok {
		for _, raw := range details {
			entry, _ := raw.(map[string]any)
			if entry == nil {
				continue
			}
			typ, _ := entry["@type"].(string)
			if !info.hasRetryAfter && (strings.HasSuffix(typ, "google.rpc.RetryInfo") || entry["retryDelay"] != nil) {
				if delayStr, ok := entry["retryDelay"].(string); ok {
					info.retryAfter, info.hasRetryAfter = parseGoogleRetryDelay(delayStr)
				}
			}
			if violations, ok := entry["violations"].([]any); ok {
				for _, vRaw := range violations {
					v, _ := vRaw.(map[string]any)
					if v == nil {
						continue
					}
					if id, ok := v["quotaId"].(string); ok && safeQuotaIDPattern.MatchString(id) {
						if !slices.Contains(quotaIDs, id) {
							quotaIDs = append(quotaIDs, id)
						}
						hints = append(hints, id)
					}
					if desc, ok := v["description"].(string); ok && desc != "" {
						hints = append(hints, desc)
					}
					if metric, ok := v["quotaMetric"].(string); ok && regexp.MustCompile(`(?i)per[_\s-]?day|daily|\brpd\b`).MatchString(metric) {
						hints = append(hints, metric)
					}
				}
			}
		}
	}
	if len(quotaIDs) > 0 {
		info.quotaHint = strings.Join(quotaIDs[:min(3, len(quotaIDs))], ", ")
	}
	hard := hardQuotaPattern.MatchString(message) || slices.ContainsFunc(hints, hardQuotaPattern.MatchString)
	info.transient = !hard && (statusText == "RESOURCE_EXHAUSTED" || transientRatePattern.MatchString(message))
	return info
}

func isContextLimit(err error) bool {
	var provider *ProviderHTTPError
	return errors.As(err, &provider) && provider.contextLimit
}

func providerHTTPFailure(res *http.Response) (ProviderHTTPError, []byte) {
	failure := ProviderHTTPError{Status: res.StatusCode}
	readDetails := failure.Status == http.StatusBadRequest || failure.Status == http.StatusRequestEntityTooLarge || failure.Status == http.StatusUnprocessableEntity
	if !readDetails && failure.Status != http.StatusTooManyRequests && failure.Status < http.StatusInternalServerError {
		return failure, nil
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
	if readDetails {
		failure.contextLimit = contextLimitMessage.Match(body)
	}
	if failure.Status == http.StatusBadRequest {
		detail := bytes.ToLower(body)
		failure.invalidKey = bytes.Contains(detail, []byte("api_key_invalid")) || bytes.Contains(detail, []byte("api key not valid"))
	}
	return failure, body
}

func (e *ProviderHTTPError) Kind() string {
	switch {
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden || e.invalidKey:
		return "auth"
	case e.Status == http.StatusNotFound:
		return "not_found"
	case e.Status == http.StatusTooManyRequests:
		return "rate_limit"
	case e.contextLimit:
		return "context_length"
	case e.Status >= http.StatusInternalServerError:
		return "server"
	default:
		return "bad_request"
	}
}

func (e *ProviderHTTPError) Error() string {
	if e.message != "" {
		return e.message
	}
	switch e.Kind() {
	case "auth":
		return fmt.Sprintf("The provider denied access (HTTP %d). Check your API key and permissions in AI Settings.", e.Status)
	case "not_found":
		return "The provider could not find the model or endpoint (HTTP 404). Check the model and server address in AI Settings."
	case "rate_limit":
		wait := "Wait and retry"
		if secs := int(math.Ceil(e.retryAfter.Seconds())); secs >= 1 {
			wait = fmt.Sprintf("Wait %d s and retry", secs)
		}
		hint := ""
		if e.quotaHint != "" {
			hint = " [" + e.quotaHint + "]"
		}
		return fmt.Sprintf("The provider’s rate limit or quota was reached (HTTP 429). %s, or switch providers in AI Settings.%s", wait, hint)
	case "context_length":
		return "The input exceeds the provider’s context window. Shorten your request or start a new chat."
	case "server":
		return fmt.Sprintf("The provider is having trouble (HTTP %d). Try again in a minute or switch providers in AI Settings.", e.Status)
	default:
		return fmt.Sprintf("The provider rejected the request (HTTP %d). Check the model and server address in AI Settings.", e.Status)
	}
}
