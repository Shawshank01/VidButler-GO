package ai

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

type fields = map[string]any

func define[T any](name, desc string, props fields, required []string, build func(T) (Action, error), optionalAtRuntime ...string) Tool {
	schema := fields{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return Tool{Declaration{name, desc, schema}, func(args json.RawMessage) (Action, error) {
		var supplied map[string]json.RawMessage
		if json.Unmarshal(args, &supplied) != nil || supplied == nil {
			return Action{}, media.ValidationError("Tool arguments must be a JSON object.")
		}
		for key := range supplied {
			if _, allowed := props[key]; !allowed {
				return Action{}, media.ValidationError("Invalid arguments: unexpected tool parameter.")
			}
		}
		clean := make(map[string]json.RawMessage, len(props))
		for key, property := range props {
			raw := supplied[key]
			if len(raw) == 0 || string(raw) == "null" {
				continue
			}
			value, err := validateArgument(key, raw, property.(fields))
			if err != nil {
				return Action{}, err
			}
			clean[key] = value
		}
		for _, key := range required {
			if clean[key] == nil && !slices.Contains(optionalAtRuntime, key) {
				return Action{}, media.ValidationError(fmt.Sprintf("%q is required.", key))
			}
		}
		data, err := json.Marshal(clean)
		if err != nil {
			return Action{}, err
		}
		var v T
		if err := json.Unmarshal(data, &v); err != nil {
			return Action{}, err
		}
		return build(v)
	}}
}

func validateArgument(key string, raw json.RawMessage, property fields) (json.RawMessage, error) {
	var message string
	switch property["type"] {
	case "string":
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return nil, media.ValidationError(fmt.Sprintf("%q must be a string.", key))
		}
		value = strings.TrimSpace(value)
		var err error
		switch key {
		case "url":
			err = media.ValidateURL(value)
		case "file":
			if value != "" {
				err = media.ValidateFileHint(value)
			}
		case "start_time", "end_time":
			err = media.ValidateTimestamp(value, key)
		case "lang":
			err = media.ValidateLang(value)
		case "format_code":
			if value != "" {
				err = media.ValidateFormatCode(value)
			}
		}
		if err != nil {
			return nil, err
		}
		if allowed, ok := property["enum"].([]string); ok {
			found := value == "" && key != "media_type"
			for _, entry := range allowed {
				found = found || entry == value
			}
			if !found {
				return nil, media.ValidationError(fmt.Sprintf("%q must be one of: %s.", key, strings.Join(allowed, ", ")))
			}
		}
		return json.Marshal(value)
	case "integer":
		minimum, maximum := property["minimum"].(int64), property["maximum"].(int64)
		var value float64
		if json.Unmarshal(raw, &value) != nil || value < float64(minimum) || value > float64(maximum) || value != float64(int64(value)) {
			message = fmt.Sprintf("%q must be an integer between %d and %d.", key, minimum, maximum)
		} else {
			return json.Marshal(int64(value))
		}
	case "boolean":
		var value bool
		if json.Unmarshal(raw, &value) != nil {
			message = fmt.Sprintf("%q must be true or false.", key)
		}
	case "array":
		if key == "playlist_items" {
			var items []int
			if json.Unmarshal(raw, &items) != nil || len(items) == 0 || len(items) > media.PlaylistInspectionLimit {
				return nil, media.ValidationError("Provide 1 to 100 playlist entry numbers.")
			}
			seen := map[int]bool{}
			for _, index := range items {
				if index < 1 || index > media.PlaylistInspectionLimit || seen[index] {
					return nil, media.ValidationError("Use distinct playlist entry numbers between 1 and 100.")
				}
				seen[index] = true
			}
			return raw, nil
		}
		var value []json.RawMessage
		if json.Unmarshal(raw, &value) != nil || len(value) > 20 {
			message = `"files" must be a list of 1 to 20 file names.`
		}
	}
	if message != "" {
		return nil, media.ValidationError(message)
	}
	return raw, nil
}
