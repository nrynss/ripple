package policy

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	identifier = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	digest     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validDate(s string) bool {
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Year() > 0
}

func Validate(p Policy) error {
	if strings.TrimSpace(p.Version) == "" {
		return invalid("$.version", "missing version")
	}
	if !validDate(p.EffectiveFrom) {
		return invalid("$.effective_from", "expected YYYY-MM-DD")
	}
	if p.EffectiveUntil != "" && (!validDate(p.EffectiveUntil) || p.EffectiveUntil <= p.EffectiveFrom) {
		return invalid("$.effective_until", "expected a date after effective_from")
	}
	if len(p.Fields) == 0 {
		return invalid("$.fields", "missing input schema")
	}
	for _, name := range slices.Sorted(maps.Keys(p.Fields)) {
		path := "$.fields." + name
		if !identifier.MatchString(name) || name == "age_on_date" {
			return invalid(path, "invalid or derived field name")
		}
		typ := p.Fields[name]
		switch typ {
		case "boolean", "integer", "string", "date":
		default:
			return invalid(path, "unsupported type")
		}
		if name == "date_of_birth" && typ != "date" {
			return invalid(path, "incorrect field type")
		}
	}
	if len(p.Evidence) == 0 {
		return invalid("$.evidence", "missing evidence")
	}
	used := map[string]bool{}
	if err := p.validateExpr(p.Expression, "$.expression", 1, used); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(p.Evidence)) {
		e := p.Evidence[id]
		path := "$.evidence." + id
		if !identifier.MatchString(id) {
			return invalid(path, "invalid clause ID")
		}
		if !used[id] {
			return invalid(path, "unreferenced clause")
		}
		if strings.TrimSpace(e.Passage) == "" {
			return invalid(path+".passage", "missing passage")
		}
		if strings.TrimSpace(e.Location) == "" {
			return invalid(path+".location", "missing source location")
		}
		if !digest.MatchString(e.SourceSHA256) {
			return invalid(path+".source_sha256", "expected a lowercase SHA-256 digest")
		}
	}
	return nil
}

// age_on_date is calculated, never supplied by the case.
func (p Policy) fieldType(field string) string {
	if field == "age_on_date" && p.Fields["date_of_birth"] == "date" {
		return "integer"
	}
	return p.Fields[field]
}

func (p Policy) validateExpr(e Expr, path string, depth int, used map[string]bool) error {
	if depth > MaxDepth {
		return invalid(path, "expression exceeds maximum depth")
	}
	switch e.Op {
	case "all", "any", "not":
		if e.Field != "" || e.ClauseID != "" || e.Value != nil {
			return invalid(path, "logical nodes accept only children")
		}
		if len(e.Children) == 0 || e.Op == "not" && len(e.Children) != 1 {
			return invalid(path+".children", "invalid child count")
		}
		for i, child := range e.Children {
			if err := p.validateExpr(child, fmt.Sprintf("%s.children[%d]", path, i), depth+1, used); err != nil {
				return err
			}
		}
		return nil
	case "eq", "ne", "lt", "lte", "gt", "gte", "in", "present":
	default:
		return invalid(path+".op", "unsupported operation")
	}
	if e.Children != nil {
		return invalid(path+".children", "predicate cannot have children")
	}
	if _, ok := p.Evidence[e.ClauseID]; !ok {
		return invalid(path+".clause_id", "missing evidence for predicate")
	}
	used[e.ClauseID] = true
	typ := p.fieldType(e.Field)
	if typ == "" {
		return invalid(path+".field", "undeclared field")
	}
	switch e.Op {
	case "present":
		if e.Value != nil {
			return invalid(path+".value", "presence takes no literal")
		}
		return nil
	case "in":
		values, ok := e.Value.([]any)
		if !ok || len(values) == 0 {
			return invalid(path+".value", "expected a nonempty array")
		}
		for i, value := range values {
			if !validLiteral(typ, value) {
				return invalid(fmt.Sprintf("%s.value[%d]", path, i), "expected "+typ)
			}
		}
		return nil
	case "lt", "lte", "gt", "gte":
		if typ != "integer" && typ != "date" {
			return invalid(path+".op", "ordering requires an integer or date")
		}
	}
	if !validLiteral(typ, e.Value) {
		return invalid(path+".value", "expected "+typ)
	}
	return nil
}

// ValidLiteral reports whether value is a literal of a declared field type.
func ValidLiteral(typ string, value any) bool { return validLiteral(typ, value) }

func validLiteral(typ string, value any) bool {
	switch v := value.(type) {
	case string:
		return typ == "string" || typ == "date" && validDate(v)
	case bool:
		return typ == "boolean"
	case json.Number:
		_, err := v.Int64()
		return typ == "integer" && err == nil && json.Valid([]byte(v))
	case int, int64:
		return typ == "integer"
	}
	return false
}
