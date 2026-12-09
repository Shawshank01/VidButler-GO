package ai

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

var invalid = &classifiedError{kind: "bad_response", message: "The provider returned an invalid or incomplete response."}
var streamInterrupted = &classifiedError{kind: "network", message: "The connection to the provider was interrupted."}
var emptyReply = &classifiedError{kind: "bad_response", message: "The model returned an empty response."}
var invalidCohereCall = &classifiedError{kind: "bad_response", message: "Cohere returned an invalid tool call."}
var vertexBlockReason = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

type fragment struct{ id, name, args string }
type streamState struct {
	id          string
	onText      func(string)
	text        strings.Builder
	calls       map[int]*fragment
	parts       []object
	interaction string
	done        bool
	pending     map[int]bool

	completionIDs       map[string]int
	completionPositions []int
	completionLast      int
	completionNext      int
}

func newStream(id string, f func(string)) *streamState {
	return &streamState{id: id, onText: f, calls: map[int]*fragment{}, pending: map[int]bool{}}
}
func obj(v any) object { o, _ := v.(map[string]any); return o }
func list(v any) []any { a, _ := v.([]any); return a }
func str(v any) string { s, _ := v.(string); return s }
func idx(v any) int    { i, _ := v.(float64); return int(i) }
func arguments(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return ""
}

func cohereArguments(v any) (string, error) {
	switch v.(type) {
	case nil:
		return "", nil
	case string, map[string]any:
		return arguments(v), nil
	default:
		return "", invalidCohereCall
	}
}

func (s *streamState) emit(t string) {
	if t == "" {
		return
	}
	s.text.WriteString(t)
	if s.onText != nil {
		s.onText(t)
	}
}
func (s *streamState) call(i int) *fragment {
	f := s.calls[i]
	if f == nil {
		f = &fragment{}
		s.calls[i] = f
	}
	return f
}

func (s *streamState) completionDelta(delta object) {
	s.emit(str(delta["content"]))
	for _, value := range list(delta["content"]) {
		s.emit(first(str(value), str(obj(value)["text"])))
	}

	calls := list(delta["tool_calls"])
	if legacy := obj(delta["function_call"]); len(calls) == 0 && legacy != nil {
		calls = []any{object{"index": float64(0), "function": legacy}}
	}
	if len(calls) == 0 {
		return
	}
	if s.completionIDs == nil {
		s.completionIDs = map[string]int{}
	}

	// Reserve explicit indices and known IDs before assigning unlabelled parallel calls.
	indices := make([]int, len(calls))
	used := make(map[int]bool, len(calls))
	for position, v := range calls {
		tc := obj(v)
		i := -1
		if index, ok := tc["index"].(float64); ok && index >= 0 && index < math.MaxInt32 && math.Trunc(index) == index {
			i = int(index)
		} else if index, ok := s.completionIDs[str(tc["id"])]; ok {
			i = index
		}
		indices[position] = i
		if i >= 0 {
			used[i] = true
			s.completionNext = max(s.completionNext, i+1)
		}
	}
	for position, v := range calls {
		tc := obj(v)
		fn := obj(tc["function"])
		id := str(tc["id"])
		name := first(str(fn["name"]), str(tc["name"]))
		i := indices[position]
		if i < 0 {
			i = s.completionLast
			if len(calls) > 1 {
				i = position
				if position < len(s.completionPositions) {
					i = s.completionPositions[position]
				}
			}
			previous := s.calls[i]
			newID := previous != nil && previous.id != "" && id != "" && id != previous.id
			// A new name after complete arguments can start another unindexed call.
			newName := len(calls) == 1 && previous != nil && previous.name != "" && name != "" &&
				!strings.HasPrefix(name, previous.name) && !strings.HasPrefix(previous.name, name) &&
				json.Valid([]byte(previous.args))
			if used[i] || newID || newName {
				i = s.completionNext
			}
			indices[position] = i
			used[i] = true
		}
		s.completionLast = i
		s.completionNext = max(s.completionNext, i+1)
		call := s.call(i)
		if id != "" && id != call.id {
			delete(s.completionIDs, call.id)
			call.id = id
			s.completionIDs[id] = i
		}
		if strings.HasPrefix(name, call.name) {
			call.name = name
		} else if !strings.HasPrefix(call.name, name) {
			call.name += name
		}
		args := fn["arguments"]
		if args == nil {
			args = fn["args"]
		}
		if args == nil {
			args = tc["arguments"]
		}
		switch args := args.(type) {
		case string:
			call.args += args
		case map[string]any:
			call.args = arguments(args)
		}
	}
	if len(calls) > 1 {
		s.completionPositions = indices
	}
}

func (s *streamState) event(data []byte) error {
	var e object
	if err := json.Unmarshal(data, &e); err != nil || e == nil {
		return invalid
	}
	typ := first(str(e["event_type"]), str(e["type"]))
	if s.id == "gemini" && typ == "error" && obj(e["error"])["code"] == "gateway_timeout" {
		return streamInterrupted
	}
	if e["error"] != nil {
		if s.id == "ollama" && ollamaToolsUnsupported(str(e["error"])) {
			return errOllamaToolsUnsupported
		}
		return invalid
	}
	d := obj(e["delta"])
	i := idx(e["index"])
	switch s.id {
	case "ollama":
		m := obj(e["message"])
		s.emit(str(m["content"]))
		if calls := list(m["tool_calls"]); len(calls) > 0 {
			clear(s.calls)
			for i, val := range calls {
				f := obj(obj(val)["function"])
				s.calls[i] = &fragment{fmt.Sprintf("local-%d", i), str(f["name"]), arguments(f["arguments"])}
			}
		}
		s.done = e["done"] == true
	case "openai-compatible":
		choices := list(e["choices"])
		if len(choices) == 0 {
			return nil
		}
		ch := obj(choices[0])
		s.completionDelta(obj(ch["delta"]))
		if str(ch["finish_reason"]) != "" {
			s.done = true
		}
	case "cohere":
		m := obj(d["message"])
		tc := obj(m["tool_calls"])
		fn := obj(tc["function"])
		switch typ {
		case "content-delta":
			s.emit(str(obj(m["content"])["text"]))
		case "tool-call-start":
			if s.calls[i] != nil {
				return invalid
			}
			args, err := cohereArguments(fn["arguments"])
			if err != nil {
				return err
			}
			s.calls[i] = &fragment{str(tc["id"]), str(fn["name"]), args}
			s.pending[i] = true
		case "tool-call-delta":
			if !s.pending[i] {
				return invalid
			}
			args, err := cohereArguments(fn["arguments"])
			if err != nil {
				return err
			}
			s.calls[i].args += args
		case "tool-call-end":
			delete(s.pending, i)
		case "message-end":
			reason := str(d["finish_reason"])
			if reason == "ERROR" || reason == "TIMEOUT" || d["error"] != nil {
				return invalid
			}
			s.done = true
		}
	case "xai":
		if typ == "response.output_text.delta" {
			s.emit(str(e["delta"]))
		}
		if typ == "response.completed" {
			resp := obj(e["response"])
			if resp == nil {
				return invalid
			}
			s.done = true
			var full strings.Builder
			for _, v := range list(resp["output"]) {
				o := obj(v)
				if o["type"] == "function_call" {
					s.calls[len(s.calls)] = &fragment{first(str(o["call_id"]), str(o["id"])), str(o["name"]), arguments(o["arguments"])}
				}
				for _, p := range list(o["content"]) {
					if obj(p)["type"] == "output_text" {
						full.WriteString(str(obj(p)["text"]))
					}
				}
			}
			if s.text.Len() == 0 {
				s.emit(full.String())
			}
		}
	case "gemini":
		switch typ {
		case "error":
			return invalid
		case "step.start":
			step := obj(e["step"])
			if step["type"] == "function_call" {
				s.calls[i] = &fragment{first(str(step["id"]), str(step["call_id"])), str(step["name"]), arguments(step["arguments"])}
			}
		case "step.delta":
			if f := s.calls[i]; f != nil {
				f.args += first(str(d["partial_arguments"]), first(str(d["arguments_delta"]), first(str(d["arguments"]), str(d["text"]))))
			} else if d["type"] != "thought" {
				s.emit(str(d["text"]))
			}
		case "interaction.completed":
			inter := obj(e["interaction"])
			if inter == nil || inter["error"] != nil {
				return invalid
			}
			s.interaction = str(inter["id"])
			s.done = true
			if steps := list(inter["steps"]); len(steps) > 0 {
				s.calls = map[int]*fragment{}
				var full strings.Builder
				for j, v := range steps {
					step := obj(v)
					switch step["type"] {
					case "function_call":
						s.calls[j] = &fragment{first(str(step["id"]), str(step["call_id"])), str(step["name"]), arguments(step["arguments"])}
					case "model_output":
						full.WriteString(str(step["content"]))
						for _, v := range list(step["content"]) {
							if obj(v)["type"] == "text" {
								full.WriteString(str(obj(v)["text"]))
							}
						}
					}
				}
				if s.text.Len() == 0 {
					s.emit(full.String())
				}
			}
		}
	case "vertex-ai":
		if reason := str(obj(e["promptFeedback"])["blockReason"]); reason != "" {
			message := "Vertex AI Express blocked the prompt."
			if vertexBlockReason.MatchString(reason) {
				message = fmt.Sprintf("Vertex AI Express blocked the prompt (%s).", reason)
			}
			return &classifiedError{kind: "bad_response", message: message}
		}
		for _, v := range list(e["candidates"]) {
			cand := obj(v)
			for _, v := range list(obj(cand["content"])["parts"]) {
				p := obj(v)
				s.parts = append(s.parts, p)
				if p["thought"] != true {
					s.emit(str(p["text"]))
				}
				if fc := obj(p["functionCall"]); fc != nil {
					n := len(s.calls)
					s.calls[n] = &fragment{first(str(fc["id"]), fmt.Sprintf("local-%d", n)), str(fc["name"]), arguments(fc["args"])}
				}
			}
			if r := str(cand["finishReason"]); r != "" {
				if r != "STOP" && (r != "MAX_TOKENS" || len(s.calls) > 0) {
					return invalid
				}
				s.done = true
			}
		}
	}
	return nil
}
func (s *streamState) finish() (Message, error) {
	if !s.done || len(s.pending) > 0 {
		return Message{}, invalid
	}
	m := Message{Role: "assistant", Text: s.text.String(), Interaction: s.interaction}
	if len(s.parts) > 0 {
		m.Native, _ = json.Marshal(s.parts)
	}
	if len(s.calls) == 0 && strings.TrimSpace(m.Text) == "" {
		return m, emptyReply
	}
	var indices []int
	for i := range s.calls {
		indices = append(indices, i)
	}
	sort.Ints(indices)
	seen := map[string]bool{}
	for _, i := range indices {
		f := s.calls[i]
		id := f.id
		if id == "" && (s.id == "openai-compatible" || s.id == "xai" || s.id == "gemini") {
			id = "call_" + rand.Text()
		}
		args := first(f.args, "{}")
		var o object
		if id == "" || seen[id] || strings.TrimSpace(f.name) == "" {
			return Message{}, invalid
		}
		if json.Unmarshal([]byte(args), &o) != nil || o == nil {
			if s.id == "cohere" {
				return Message{}, invalidCohereCall
			}
			args = "{}"
		}
		seen[id] = true
		m.Calls = append(m.Calls, Call{id, f.name, json.RawMessage(args)})
	}
	return m, nil
}
