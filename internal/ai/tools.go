package ai

import (
	"bytes"

	"encoding/json"
	"errors"

	"io"
)

type fields = map[string]any

func define[T any](name, desc string, props fields, required []string, build func(T) (Action, error)) Tool {
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return Tool{Declaration{name, desc, schema}, func(args json.RawMessage) (Action, error) {
		if len(bytes.TrimSpace(args)) == 0 || bytes.TrimSpace(args)[0] != '{' {
			return Action{}, errors.New("expected object")
		}
		var supplied map[string]json.RawMessage
		if e := json.Unmarshal(args, &supplied); e != nil {
			return Action{}, e
		}
		for key := range supplied {
			if _, ok := props[key]; !ok {
				return Action{}, errors.New("unknown argument")
			}
		}
		for _, key := range required {
			raw, ok := supplied[key]
			if !ok || string(raw) == "null" {
				return Action{}, errors.New("missing required argument")
			}
		}
		var v T
		d := json.NewDecoder(bytes.NewReader(args))
		d.DisallowUnknownFields()
		if e := d.Decode(&v); e != nil {
			return Action{}, e
		}
		if d.Decode(new(any)) != io.EOF {
			return Action{}, errors.New("trailing data")
		}
		return build(v)
	}}
}
