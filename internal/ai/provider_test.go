package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func TestProviderStreams(t *testing.T) {
	for id, events := range map[string][]string{
		"cohere":            {`{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"a","function":{"name":"list_downloads"}}}}}`, `{"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":"{}"}}}}}`, `{"type":"tool-call-end","index":0}`, `{"type":"message-end","delta":{"finish_reason":"TOOL_CALL"}}`},
		"gemini":            {`{"type":"interaction.completed","interaction":{"id":"prev","steps":[{"type":"function_call","id":"a","name":"list_downloads","arguments":{}}]}}`},
		"vertex-ai":         {`{"candidates":[{"content":{"parts":[{"thoughtSignature":"signature","functionCall":{"id":"a","name":"list_downloads","args":{}}}]},"finishReason":"STOP"}]}`},
		"xai":               {`{"type":"response.completed","response":{"output":[{"type":"function_call","call_id":"a","name":"list_downloads","arguments":"{}"}]}}`},
		"ollama":            {`{"message":{"tool_calls":[{"function":{"name":"list_downloads","arguments":{}}}]},"done":true}`},
		"openai-compatible": {`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"list_downloads","arguments":"{"}}]}}]}`, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}`},
	} {
		t.Run(id, func(t *testing.T) {
			client, e := NewClient(id, settings.Config{Model: "fixture"}, "test-key")
			if e != nil {
				t.Fatal(e)
			}
			attempts := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts++
				if attempts == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(503)
					return
				}
				var payload object
				if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["tools"] == nil {
					t.Error("missing declaration")
				}
				for _, event := range events {
					if id != "ollama" {
						event = "data: " + event + "\n"
					}
					w.Write([]byte(event + "\n"))
				}
			}))
			defer srv.Close()
			client.endpoint = srv.URL
			tools := MediaTools(&media.Runner{}, media.Context{})
			h := []Message{{Role: "user", Text: "list files"}}
			m, e := client.Chat(t.Context(), h, []Declaration{tools[0].Declaration}, nil)
			if e != nil || len(m.Calls) != 1 || m.Calls[0].Name != "list_downloads" || attempts != 2 {
				t.Fatal(m, e)
			}
			h = append(h, m, Message{Role: "tool", ID: m.Calls[0].ID, Name: "list_downloads", Text: "[]"})
			b, _ := json.Marshal(client.payload(instruction, h, nil))
			if !strings.Contains(string(b), "[]") {
				t.Fatal(string(b))
			}
			if id == "gemini" && !strings.Contains(string(b), "previous_interaction_id") {
				t.Fatal("lost interaction")
			}
			if id == "vertex-ai" && !strings.Contains(string(b), "signature") {
				t.Fatal("lost signature")
			}
		})
	}
}

func TestVertexToolResultsUseObjectResponses(t *testing.T) {
	client := Client{id: "vertex-ai"}
	for _, tc := range []struct{ text, want string }{
		{` {"ok":true,"bytes":9007199254740993} `, `{"ok":true,"bytes":9007199254740993}`},
		{`"done"`, `{"result":"done"}`},
		{`["file.mp4"]`, `{"result":["file.mp4"]}`},
	} {
		history := []Message{{Role: "tool", Name: "fixture", Text: tc.text, ID: "fixture-id"}}
		contents := client.payload("", history, nil)["contents"].([]object)
		part := contents[0]["parts"].([]object)[0]
		response := obj(part["functionResponse"])
		got, err := json.Marshal(response["response"])
		if err != nil || string(got) != tc.want || response["id"] != "fixture-id" {
			t.Fatalf("tool result %q became %s, error %v", tc.text, got, err)
		}
	}
}

func TestVertexReportsPromptBlockReason(t *testing.T) {
	const blocked = `{"promptFeedback":{"blockReason":"SAFETY"}}`
	client := Client{id: "vertex-ai"}
	_, streamErr := client.stream(strings.NewReader("data: "+blocked+"\n\n"), nil)
	_, documentErr := client.document(strings.NewReader(blocked), nil)
	for _, err := range []error{streamErr, documentErr} {
		if FailureKind(err) != "bad_response" || !strings.Contains(err.Error(), "blocked the prompt (SAFETY)") {
			t.Fatal(err)
		}
	}
}

func TestCohereRejectsMalformedToolArguments(t *testing.T) {
	client := Client{id: "cohere"}
	for _, args := range []string{`{"file":`, `[]`, `null`, `false`} {
		t.Run(args, func(t *testing.T) {
			const end = "data: {\"type\":\"tool-call-end\",\"index\":0}\n\n" +
				"data: {\"type\":\"message-end\",\"delta\":{\"finish_reason\":\"TOOL_CALL\"}}\n\n"
			const start = `{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"a","function":{"name":"fixture"}}}}}`
			delta := fmt.Sprintf(`{"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":%q}}}}}`, args)
			doc := fmt.Sprintf(`{"message":{"tool_calls":[{"id":"a","function":{"name":"fixture","arguments":%q}}]}}`, args)
			_, streamErr := client.stream(strings.NewReader("data: "+start+"\n\ndata: "+delta+"\n\n"+end), nil)
			_, documentErr := client.document(strings.NewReader(doc), nil)
			for _, err := range []error{streamErr, documentErr} {
				if FailureKind(err) != "bad_response" || !errors.Is(err, invalidCohereCall) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestOllamaUsesLatestToolCalls(t *testing.T) {
	const body = `{"message":{"content":"I will ","tool_calls":[{"function":{"name":"fixture","arguments":{"file":"old.mp4"}}},{"function":{"name":"obsolete"}}]}}
{"message":{"content":"check the file.","tool_calls":[{"function":{"name":"fixture","arguments":{"file":"new.mp4"}}}]}}
{"message":{"content":"","tool_calls":[]},"done":true}
`
	client := Client{id: "ollama"}
	message, err := client.stream(strings.NewReader(body), nil)
	if err != nil || message.Text != "I will check the file." || len(message.Calls) != 1 ||
		message.Calls[0].Name != "fixture" || string(message.Calls[0].Args) != `{"file":"new.mp4"}` {
		t.Fatal(message, err)
	}
}

func TestOllamaExplainsModelsWithoutTools(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				io.WriteString(w, `{"error":"fixture/private-details DOES NOT SUPPORT TOOLS"}`+"\n")
			}))
			defer server.Close()
			client, err := NewClient("ollama", settings.Config{BaseURL: server.URL, Model: "fixture"}, "")
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Chat(t.Context(), nil, nil, nil)
			if FailureKind(err) != "bad_request" || !strings.Contains(err.Error(), `Ollama model "fixture" does not support tool calling`) ||
				!strings.Contains(err.Error(), "Choose a model with tool support") || strings.Contains(err.Error(), "private-details") {
				t.Fatal(err)
			}
			var httpErr *ProviderHTTPError
			if status != http.StatusOK && (!errors.As(err, &httpErr) || httpErr.Status != status) {
				t.Fatal(err)
			}
		})
	}
}

func TestTruncationAndRetryLimits(t *testing.T) {
	client := Client{id: "cohere"}
	if _, e := client.stream(strings.NewReader("data: {}\n\n"), nil); e == nil {
		t.Fatal("accepted incomplete response")
	}
	for _, h := range []string{"", "61", "9999999999999999999"} {
		if _, _, _, ok, _ := resolveRetryPlan(429, h, nil, 0, 0); ok {
			t.Fatal(h)
		}
	}
}

type scripted struct {
	turn int
	link string
}

func (p *scripted) Chat(_ context.Context, h []Message, _ []Declaration, _ func(string)) (Message, error) {
	p.turn++
	if p.turn == 1 {
		return Message{Calls: []Call{{"id", "read", json.RawMessage(`{}`)}}}, nil
	}
	return Message{Text: h[len(h)-1].Text}, nil
}
func TestProvenance(t *testing.T) {
	ran := false
	tool := Tool{Declaration: Declaration{Name: "read"}, Prepare: func(json.RawMessage) (Action, error) {
		return Action{URL: "https://other.invalid/", Run: func(context.Context) (any, error) { ran = true; return "ok", nil }}, nil
	}}
	a := Agent{}
	reply, e := a.Turn(t.Context(), &scripted{}, []Tool{tool}, "read https://user.invalid", "risky", nil, nil)
	if e != nil || ran || !strings.Contains(reply.Text, "denied") {
		t.Fatal(reply, e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond*10)
	defer cancel()
	_, e = a.Turn(ctx, &scripted{}, []Tool{tool}, "again", "always", func(context.Context, Approval) <-chan bool { return nil }, nil)
	if e == nil || ran {
		t.Fatal("cancellation failed")
	}
}

func TestSubtitleErrorsReachModelAndRenderer(t *testing.T) {
	for _, e := range []error{media.ErrSubtitleUnavailable, media.ErrSubtitleNotSaved} {
		t.Run(e.Error(), func(t *testing.T) {
			tool := Tool{Declaration: Declaration{Name: "read"}, Prepare: func(json.RawMessage) (Action, error) {
				return Action{Run: func(context.Context) (any, error) { return nil, e }}, nil
			}}
			var toolResult map[string]any
			ctx := WithEvents(t.Context(), func(event map[string]any) {
				if event["type"] == "tool_result" {
					toolResult = event
				}
			})
			var a Agent
			reply, err := a.Turn(ctx, &scripted{}, []Tool{tool}, "read subtitles", "risky", nil, nil)
			var modelResult map[string]any
			if err != nil || json.Unmarshal([]byte(reply.Text), &modelResult) != nil || modelResult["error"] != e.Error() {
				t.Fatal(reply, err)
			}
			rendererResult, _ := toolResult["result"].(map[string]any)
			if toolResult["ok"] != false || rendererResult["error"] != e.Error() || rendererResult["errorKind"] != modelResult["errorKind"] {
				t.Fatal(toolResult)
			}
			if e == media.ErrSubtitleUnavailable && modelResult["errorKind"] != "subtitle_unavailable" {
				t.Fatal(modelResult)
			}
		})
	}
}
