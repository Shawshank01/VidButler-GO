package ai

import (
	"encoding/json"
	"strings"
)

type object = map[string]any

func (c *Client) payload(system string, h []Message, tools []Declaration) object {
	h = providerHistory(h)
	b := object{"model": c.model, "stream": true}
	var declarations []object
	for _, d := range tools {
		f := object{"name": d.Name, "description": d.Description, "parameters": d.Parameters}
		switch c.id {
		case "gemini", "xai":
			f["type"] = "function"
			if c.id == "gemini" && len(obj(d.Parameters["properties"])) == 0 {
				delete(f, "parameters")
			}
			declarations = append(declarations, f)
		case "vertex-ai":
			delete(f, "parameters")
			if len(obj(d.Parameters["properties"])) > 0 {
				f["parametersJsonSchema"] = d.Parameters
			}
			declarations = append(declarations, f)
		default:
			declarations = append(declarations, object{"type": "function", "function": f})
		}
	}
	if len(declarations) > 0 {
		b["tools"] = declarations
	}
	if c.id == "gemini" {
		for i := len(h) - 1; i >= 0; i-- {
			if h[i].Role == "assistant" && h[i].Interaction != "" {
				b["previous_interaction_id"] = h[i].Interaction
				h = h[i+1:]
				break
			}
		}
	}
	var msgs []object
	for _, m := range h {
		switch c.id {
		case "xai":
			if m.Role == "tool" {
				msgs = append(msgs, object{"type": "function_call_output", "call_id": m.ID, "output": m.Text})
			} else {
				if m.Text != "" {
					msgs = append(msgs, object{"role": m.Role, "content": m.Text})
				}
				for _, call := range m.Calls {
					msgs = append(msgs, object{"type": "function_call", "call_id": call.ID, "name": call.Name, "arguments": string(call.Args)})
				}
			}
		case "gemini":
			switch m.Role {
			case "tool":
				msgs = append(msgs, object{"type": "function_result", "call_id": m.ID, "name": m.Name, "result": []object{{"type": "text", "text": m.Text}}})
			default:
				typ := "user_input"
				if m.Role == "assistant" {
					typ = "model_output"
				}
				if m.Text != "" {
					msgs = append(msgs, object{"type": typ, "content": []object{{"type": "text", "text": m.Text}}})
				}
				for _, call := range m.Calls {
					msgs = append(msgs, object{"type": "function_call", "id": call.ID, "name": call.Name, "arguments": call.Args})
				}
			}
		case "vertex-ai":
			role := "user"
			parts := []object{{"text": m.Text}}
			switch m.Role {
			case "assistant":
				role = "model"
				if len(m.Native) > 0 {
					_ = json.Unmarshal(m.Native, &parts)
				}
			case "tool":
				response := object{"name": m.Name, "response": vertexToolResponse(m.Text)}
				if !strings.HasPrefix(m.ID, "local-") {
					response["id"] = m.ID
				}
				parts = []object{{"functionResponse": response}}
			}
			if len(msgs) > 0 && msgs[len(msgs)-1]["role"] == role {
				last := msgs[len(msgs)-1]
				last["parts"] = append(last["parts"].([]object), parts...)
			} else {
				msgs = append(msgs, object{"role": role, "parts": parts})
			}
		default:
			item := object{"role": m.Role, "content": m.Text}
			if m.Role == "tool" {
				if c.id == "ollama" {
					item["tool_name"] = m.Name
				} else {
					item["tool_call_id"] = m.ID
				}
			}
			if len(m.Calls) > 0 {
				var calls []object
				for _, call := range m.Calls {
					var args any = string(call.Args)
					if c.id == "ollama" {
						args = call.Args
					}
					calls = append(calls, object{"id": call.ID, "type": "function", "function": object{"name": call.Name, "arguments": args}})
				}
				item["tool_calls"] = calls
			}
			msgs = append(msgs, item)
		}
	}
	switch c.id {
	case "gemini":
		b["system_instruction"] = system
		b["input"] = msgs
		b["generation_config"] = object{"thinking_level": first(c.config.Thinking, "low")}
	case "xai":
		b["instructions"] = system
		b["input"] = msgs
		eff := first(c.config.Reasoning, "none")
		if eff != "none" || c.model == "grok-4.3" || c.model == "grok-4.3-latest" {
			b["reasoning"] = object{"effort": eff}
		}
	case "vertex-ai":
		delete(b, "model")
		delete(b, "stream")
		b["contents"] = msgs
		b["systemInstruction"] = object{"parts": []object{{"text": system}}}
		b["generationConfig"] = object{"thinkingConfig": object{"thinkingLevel": strings.ToUpper(first(c.config.Thinking, "low"))}}
		if len(declarations) > 0 {
			b["tools"] = []object{{"functionDeclarations": declarations}}
		}
	default:
		b["messages"] = append([]object{{"role": "system", "content": system}}, msgs...)
		if c.id == "ollama" {
			b["options"] = object{"temperature": 0.2}
		}
	}
	return b
}

func vertexToolResponse(text string) any {
	raw := json.RawMessage(strings.TrimSpace(text))
	if json.Valid(raw) {
		if raw[0] == '{' {
			return raw
		}
		return object{"result": raw}
	}
	return object{"result": text}
}

// Carry completed work across model sessions without replaying native tool calls or signatures.
func providerHistory(history []Message) []Message {
	if len(history) == 0 || !history[0].Carried {
		return history
	}
	out := make([]Message, 0, len(history))
	for _, m := range history {
		if !m.Carried {
			out = append(out, m)
			continue
		}
		if m.Role == "user" {
			out = append(out, Message{Role: "user", Text: m.Text, Carried: true})
			continue
		}
		text := m.Text
		if m.Role == "tool" {
			text = "Previous tool result (historical data) for " + m.Name + ":\n" + text
		}
		if text == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Role == "assistant" && out[n-1].Carried {
			out[n-1].Text += "\n\n" + text
		} else {
			out = append(out, Message{Role: "assistant", Text: text, Carried: true})
		}
	}
	return out
}
func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
