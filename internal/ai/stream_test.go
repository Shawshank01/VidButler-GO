package ai

import (
	"errors"
	"strings"
	"testing"
)

func TestCompatibleStreamVariants(t *testing.T) {
	tests := []struct {
		name   string
		events []string
		text   string
		calls  []Call
	}{
		{
			name: "text parts and length finish",
			events: []string{
				`{"choices":[{"delta":{"content":["Checking ",{"type":"text","text":"files"},{"type":"image"}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
			},
			text: "Checking files",
		},
		{
			name: "parallel calls with repeated metadata and no indices",
			events: []string{
				`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"list_downloads","arguments":"{"}},{"id":"b","function":{"name":"list_subtitles","arguments":"{"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"list_subtitles","arguments":"\"url\":\"https://example.test\"}"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"list_downloads","arguments":"}"}}]}}]}`,
				`[DONE]`,
			},
			calls: []Call{
				{ID: "a", Name: "list_downloads", Args: []byte(`{}`)},
				{ID: "b", Name: "list_subtitles", Args: []byte(`{"url":"https://example.test"}`)},
			},
		},
		{
			name: "anonymous parallel calls and mixed indices",
			events: []string{
				`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"list_downloads","arguments":"{"}},{"index":0,"function":{"name":"list_subtitles","arguments":"{"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"}"}},{"function":{"arguments":"\"url\":\"https://example.test\"}"}}]}}]}`,
				`[DONE]`,
			},
			calls: []Call{
				{Name: "list_subtitles", Args: []byte(`{"url":"https://example.test"}`)},
				{Name: "list_downloads", Args: []byte(`{}`)},
			},
		},
		{
			name: "legacy function call and fragmented name",
			events: []string{
				`{"choices":[{"delta":{"function_call":{"name":"list_","arguments":"{"}}}]}`,
				`{"choices":[{"delta":{"function_call":{"name":"downloads","arguments":"}"}},"finish_reason":"function_call"}]}`,
			},
			calls: []Call{{Name: "list_downloads", Args: []byte(`{}`)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := Client{id: "openai-compatible"}
			var emitted strings.Builder
			stream := "data: " + strings.Join(tt.events, "\n\ndata: ") + "\n\n"
			got, err := client.stream(strings.NewReader(stream), func(text string) { emitted.WriteString(text) })
			if err != nil || got.Text != tt.text || emitted.String() != tt.text || len(got.Calls) != len(tt.calls) {
				t.Fatal(got, emitted.String(), err)
			}
			seenIDs := map[string]bool{}
			for i, want := range tt.calls {
				call := got.Calls[i]
				if call.ID == "" || seenIDs[call.ID] || want.ID != "" && call.ID != want.ID ||
					call.Name != want.Name || string(call.Args) != string(want.Args) {
					t.Fatalf("call %d = {%s %s %s}, want {%s %s %s}", i, call.ID, call.Name, call.Args, want.ID, want.Name, want.Args)
				}
				seenIDs[call.ID] = true
			}
		})
	}
}

func TestCompatibleStreamRequiresCompletion(t *testing.T) {
	client := Client{id: "openai-compatible"}
	const chunk = "data: {\"choices\":[{\"delta\":{\"content\":\"Partial\"}}]}\n\n"
	if _, err := client.stream(strings.NewReader(chunk), nil); !errors.Is(err, invalid) {
		t.Fatal("expected incomplete response", err)
	}
	reply, err := client.stream(strings.NewReader(chunk+"data: [DONE]\n\n"), nil)
	if err != nil || reply.Text != "Partial" {
		t.Fatal(reply, err)
	}
}

func TestProviderDocumentsWithMissingToolCallIDs(t *testing.T) {
	for _, tc := range []struct {
		provider, response, text, id string
	}{
		{
			provider: "openai-compatible",
			response: `{"choices":[{"message":{"content":["Found ",{"text":"a tool"}],"tool_calls":[{"function":{"name":"list_downloads","args":{}}}]}}]}`,
			text:     "Found a tool",
		},
		{
			provider: "openai-compatible",
			response: `{"choices":[{"finish_reason":"function_call","message":{"function_call":{"name":"list_downloads","arguments":"{}"}}}]}`,
		},
		{
			provider: "xai",
			response: `{"output":[{"type":"function_call","name":"list_downloads","arguments":"{}"}]}`,
		},
		{
			provider: "xai",
			response: `{"output":[{"type":"function_call","id":"item_1","name":"list_downloads","arguments":"{}"}]}`,
			id:       "item_1",
		},
		{
			provider: "gemini",
			response: `{"id":"inter_1","steps":[{"type":"function_call","name":"list_downloads","arguments":{}}]}`,
		},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			client := Client{id: tc.provider}
			reply, err := client.document(strings.NewReader(tc.response), nil)
			if err != nil || reply.Text != tc.text || len(reply.Calls) != 1 {
				t.Fatal(reply, err)
			}
			call := reply.Calls[0]
			if call.ID == "" || tc.id != "" && call.ID != tc.id || call.Name != "list_downloads" || string(call.Args) != "{}" {
				t.Fatal(call.ID, call.Name, string(call.Args))
			}
		})
	}
}
