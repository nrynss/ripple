// Package policy defines Ripple's closed, data-only policy language.
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

const MaxDepth = 16
const maxDocumentBytes = 1 << 20

// Policy applies from EffectiveFrom through the day before EffectiveUntil.
// An omitted end date means the policy is open-ended. Evidence is indexed
// by stable clause ID and Fields maps raw input names to scalar types.
type Policy struct {
	Version        string              `json:"version"`
	EffectiveFrom  string              `json:"effective_from"`
	EffectiveUntil string              `json:"effective_until,omitempty"`
	Fields         map[string]string   `json:"fields"`
	Evidence       map[string]Evidence `json:"evidence"`
	Expression     Expr                `json:"expression"`
}

// Evidence points to an archived source. Verifying the passage against its
// bytes is the responsibility of the caller with access to the archive.
type Evidence struct {
	Passage      string `json:"passage"`
	SourceSHA256 string `json:"source_sha256"`
	Location     string `json:"location"`
}

// Expr is either a logical node with children or a cited predicate.
// Parsed integer literals are json.Number. Membership uses []any.
type Expr struct {
	Op       string `json:"op"`
	Children []Expr `json:"children,omitempty"`
	Field    string `json:"field,omitempty"`
	Value    any    `json:"value,omitempty"`
	ClauseID string `json:"clause_id,omitempty"`
}

type ValidationError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string { return e.Path + ": " + e.Message }

func invalid(path, message string) error { return &ValidationError{path, message} }

func Parse(data []byte) (Policy, error) {
	var p Policy
	if err := p.UnmarshalJSON(data); err != nil {
		return Policy{}, err
	}
	return p, nil
}

func (p *Policy) UnmarshalJSON(data []byte) error {
	if len(data) > maxDocumentBytes || !utf8.Valid(data) || !json.Valid(data) {
		return invalid("$", "expected a single UTF-8 JSON document up to 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := checkShape(decoder, "$", "policy", 0); err != nil {
		return err
	}

	type wire Policy
	var next wire
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&next); err != nil {
		return invalid("$", err.Error())
	}
	if err := Validate(Policy(next)); err != nil {
		return err
	}
	// JSON escaping can enlarge a document. Keep canonical output readable
	// by this same parser when the policy is persisted and reopened.
	if len(data) > maxDocumentBytes/6 {
		if wireBytes, err := json.Marshal(next); err != nil || len(wireBytes) > maxDocumentBytes {
			return invalid("$", "canonical policy exceeds 1 MiB")
		}
	}
	*p = Policy(next)
	return nil
}

// encoding/json alone accepts duplicate keys, case-folded field names and
// null for scalar fields. Check the wire shape before decoding into Go.
var properties = map[string]map[string]string{
	"policy":   {"version": "string", "effective_from": "string", "effective_until": "string", "fields": "fields", "evidence": "evidence", "expression": "expr"},
	"expr":     {"op": "string", "children": "children", "field": "string", "value": "value", "clause_id": "string"},
	"citation": {"passage": "string", "source_sha256": "string", "location": "string"},
}

func checkShape(d *json.Decoder, path, kind string, depth int) error {
	if kind == "expr" {
		depth++
		if depth > MaxDepth {
			return invalid(path, "expression exceeds maximum depth")
		}
	}
	// Parse already checked JSON syntax. Each call consumes exactly one value.
	token, _ := d.Token()
	switch kind {
	case "string":
		if v, ok := token.(string); !ok || v == "" {
			return invalid(path, "expected a nonempty string")
		}
		return nil
	case "value", "literal":
		if token != json.Delim('[') || kind == "literal" {
			switch token.(type) {
			case bool, string, json.Number:
				return nil
			}
			return invalid(path, "expected a scalar literal")
		}
		fallthrough
	case "children":
		if token != json.Delim('[') || !d.More() {
			return invalid(path, "expected a nonempty array")
		}
		element := "literal"
		if kind == "children" {
			element = "expr"
		}
		for i := 0; d.More(); i++ {
			if err := checkShape(d, fmt.Sprintf("%s[%d]", path, i), element, depth); err != nil {
				return err
			}
		}
		d.Token()
		return nil
	}
	if token != json.Delim('{') {
		return invalid(path, "expected an object")
	}
	seen := map[string]bool{}
	for d.More() {
		key, _ := d.Token()
		name := key.(string)
		child := path + "." + name
		if seen[name] {
			return invalid(child, "duplicate key")
		}
		seen[name] = true
		next := properties[kind][name]
		switch kind {
		case "fields":
			next = "string"
		case "evidence":
			next = "citation"
		}
		if next == "" {
			return invalid(child, "unknown property")
		}
		if err := checkShape(d, child, next, depth); err != nil {
			return err
		}
	}
	d.Token()
	return nil
}
