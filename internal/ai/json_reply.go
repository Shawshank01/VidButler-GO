package ai

import (
	"encoding/json"
	"errors"
	"io"
)

// Some compatible servers return one JSON document even when streaming is requested.
func (c *Client) document(body io.Reader, onText func(string)) (Message, error) {
	b, e := io.ReadAll(io.LimitReader(body, (8<<20)+1))
	if e != nil || len(b) > 8<<20 {
		return Message{}, invalid
	}
	var doc object
	if json.Unmarshal(b, &doc) != nil || doc["error"] != nil {
		return Message{}, invalid
	}
	s := newStream(c.id, onText)
	var event object
	switch c.id {
	case "xai":
		event = object{"type": "response.completed", "response": doc}
	case "gemini":
		event = object{"type": "interaction.completed", "interaction": doc}
		if len(list(doc["steps"])) == 0 {
			s.emit(str(doc["output_text"]))
		}
	case "vertex-ai", "ollama":
		event = doc
	case "cohere", "openai-compatible":
		var m object
		if c.id == "cohere" {
			m = obj(doc["message"])
			if doc["finish_reason"] == "ERROR" || doc["finish_reason"] == "TIMEOUT" {
				return Message{}, invalid
			}
			for _, v := range list(m["content"]) {
				p := obj(v)
				if p["type"] == "text" {
					s.emit(str(p["text"]))
				}
			}
		} else {
			choices := list(doc["choices"])
			if len(choices) == 0 {
				return Message{}, invalid
			}
			ch := obj(choices[0])
			if ch["finish_reason"] != "stop" && ch["finish_reason"] != "tool_calls" {
				return Message{}, invalid
			}
			m = obj(ch["message"])
			s.emit(str(m["content"]))
		}
		for i, v := range list(m["tool_calls"]) {
			tc := obj(v)
			f := obj(tc["function"])
			s.calls[i] = &fragment{str(tc["id"]), str(f["name"]), arguments(f["arguments"])}
		}
		s.done = true
	default:
		return Message{}, errors.New("unknown provider")
	}
	if event != nil {
		data, _ := json.Marshal(event)
		if e = s.event(data); e != nil {
			return Message{}, e
		}
	}
	return s.finish()
}
