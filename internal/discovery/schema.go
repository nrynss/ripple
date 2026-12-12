package discovery

import (
	"encoding/json"
	"slices"
)

// Accept only the small input vocabulary the adapters can supply. Reject
// unrecognised validation constraints instead of guessing whether they pass.
func compatible(cap Capability, input json.RawMessage) bool {
	var root map[string]json.RawMessage
	if json.Unmarshal(input, &root) != nil || string(root["type"]) != `"object"` {
		return false
	}
	for k, v := range root {
		switch k {
		case "type", "properties", "required", "$schema", "description", "title":
		case "additionalProperties":
			if string(v) != "true" && string(v) != "false" {
				return false
			}
		default:
			return false
		}
	}
	var properties map[string]map[string]json.RawMessage
	var required []string
	if json.Unmarshal(root["properties"], &properties) != nil || json.Unmarshal(root["required"], &required) != nil {
		return false
	}
	fields := []string{"url"}
	if cap == Translate {
		fields = []string{"text", "target_language"}
	}
	slices.Sort(required)
	slices.Sort(fields)
	if !slices.Equal(required, fields) {
		return false
	}
	for _, field := range fields {
		prop := properties[field]
		if string(prop["type"]) != `"string"` {
			return false
		}
		for k := range prop {
			if k != "type" && k != "description" && k != "title" {
				return false
			}
		}
	}
	return true
}
