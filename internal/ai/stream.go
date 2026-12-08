package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var invalid = errors.New("invalid or incomplete provider response")
var streamInterrupted = errors.New("provider stream interrupted")
var emptyReply = errors.New("the model returned an empty response")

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
		return invalid
	}
	d := obj(e["delta"])
	i := idx(e["index"])
	switch s.id {
	case "ollama":
		m := obj(e["message"])
		s.emit(str(m["content"]))
		for _, val := range list(m["tool_calls"]) {
			f := obj(obj(val)["function"])
			n := len(s.calls)
			s.calls[n] = &fragment{fmt.Sprintf("local-%d", n), str(f["name"]), arguments(f["arguments"])}
		}
		s.done = e["done"] == true
	case "openai-compatible":
		choices := list(e["choices"])
		if len(choices) == 0 {
			return nil
		}
		ch := obj(choices[0])
		part := obj(ch["delta"])
		s.emit(str(part["content"]))
		for _, v := range list(part["tool_calls"]) {
			tc := obj(v)
			call := s.call(idx(tc["index"]))
			fn := obj(tc["function"])
			call.id += str(tc["id"])
			call.name += str(fn["name"])
			call.args += str(fn["arguments"])
		}
		if reason := str(ch["finish_reason"]); reason != "" {
			if reason != "stop" && reason != "tool_calls" {
				return invalid
			}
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
			s.calls[i] = &fragment{str(tc["id"]), str(fn["name"]), str(fn["arguments"])}
			s.pending[i] = true
		case "tool-call-delta":
			if !s.pending[i] {
				return invalid
			}
			s.calls[i].args += str(fn["arguments"])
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
					s.calls[len(s.calls)] = &fragment{str(o["call_id"]), str(o["name"]), arguments(o["arguments"])}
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
	if len(s.calls) == 0 && strings.TrimSpace(s.text.String()) == "" {
		return Message{}, emptyReply
	}
	m := Message{Role: "assistant", Text: s.text.String(), Interaction: s.interaction}
	if len(s.parts) > 0 {
		m.Native, _ = json.Marshal(s.parts)
	}
	var indices []int
	for i := range s.calls {
		indices = append(indices, i)
	}
	sort.Ints(indices)
	seen := map[string]bool{}
	for _, i := range indices {
		f := s.calls[i]
		args := first(f.args, "{}")
		var o object
		if f.id == "" || seen[f.id] || f.name == "" {
			return Message{}, invalid
		}
		if json.Unmarshal([]byte(args), &o) != nil || o == nil {
			args = "{}"
		}
		seen[f.id] = true
		m.Calls = append(m.Calls, Call{f.id, f.name, json.RawMessage(args)})
	}
	return m, nil
}
