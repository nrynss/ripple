package evalrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nrynss/ripple/internal/policy"
)

// SchemaVersion is the only manifest layout this build reads.
const SchemaVersion = 1

// PreservesCoverage requires that nobody covered by the given facts loses
// coverage, whatever the other facts are.
const PreservesCoverage = "preserves_coverage"

// Scheme is the data that the shared evaluator needs to judge one programme's
// amendments. It holds names, types, literals and file paths, never code.
type Scheme struct {
	Schema       int              `json:"schema"`
	ID           string           `json:"id"`
	Version      string           `json:"version"`
	Name         string           `json:"name"`
	Jurisdiction string           `json:"jurisdiction"`
	Fields       map[string]Field `json:"fields"`
	Invariants   []Invariant      `json:"invariants"`
	SuiteSHA256  string           `json:"suite_sha256"`
	Files        Files            `json:"files"`
	Outreach     Outreach         `json:"outreach"`
}

// Field is one fact on a synthetic record. A required fact is never missing.
type Field struct {
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
}

type Invariant struct {
	Kind  string         `json:"kind"`
	Given map[string]any `json:"given"`
	Seed  uint64         `json:"seed"`
}

// Files are read by the host, relative to the root of the bundle. The
// evaluator ignores them.
type Files struct {
	Baseline string   `json:"baseline"`
	Tests    string   `json:"tests"`
	Cases    string   `json:"cases"`
	Evidence []string `json:"evidence"`
}

// Outreach names the language of drafts and one template file per language.
type Outreach struct {
	Language string            `json:"language"`
	Locales  map[string]string `json:"locales"`
}

var (
	schemeID      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	jurisdiction  = regexp.MustCompile(`^[A-Z]{2}$`)
	suiteDigest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reservedNames = []string{"id", "synthetic", "old", "new", "age_on_date"}
)

func ParseScheme(data []byte) (Scheme, error) {
	var s Scheme
	fail := func(problem string) (Scheme, error) {
		return Scheme{}, errors.New("invalid scheme.json: " + problem)
	}
	if len(data) > MaxBytes || !utf8.Valid(data) || !json.Valid(data) {
		return fail("expected one JSON document")
	}
	// Read the version alone first, so a newer layout gets a clear refusal.
	var header struct {
		Schema int `json:"schema"`
	}
	if json.Unmarshal(data, &header) != nil || header.Schema != SchemaVersion {
		return fail(fmt.Sprintf("schema must be %d", SchemaVersion))
	}
	if err := strictJSON(data, &s, 4); err != nil {
		return fail(err.Error())
	}
	if !schemeID.MatchString(s.ID) || strings.TrimSpace(s.Version) == "" || strings.TrimSpace(s.Name) == "" || !jurisdiction.MatchString(s.Jurisdiction) {
		return fail("missing or malformed id, version, name or jurisdiction")
	}
	if len(s.Fields) == 0 {
		return fail("no fields")
	}
	for name, f := range s.Fields {
		if !keyName.MatchString(name) || slices.Contains(reservedNames, name) {
			return fail("invalid field name " + name)
		}
		if !slices.Contains([]string{"boolean", "integer", "string", "date"}, f.Type) || name == "date_of_birth" && f.Type != "date" {
			return fail("invalid type for " + name)
		}
	}
	if !suiteDigest.MatchString(s.SuiteSHA256) {
		return fail("invalid suite_sha256")
	}
	if len(s.Invariants) == 0 {
		return fail("no invariants")
	}
	for _, i := range s.Invariants {
		if i.Kind != PreservesCoverage || len(i.Given) == 0 {
			return fail("unsupported invariant")
		}
		for name, value := range i.Given {
			if !policy.ValidLiteral(s.Fields[name].Type, value) {
				return fail("invariant uses an invalid value for " + name)
			}
		}
	}
	if s.Outreach.Locales["en"] == "" || s.Outreach.Locales[s.Outreach.Language] == "" {
		return fail("missing outreach language or its template")
	}
	return s, nil
}

// Types is the exact input schema that both policies must declare.
func (s Scheme) Types() map[string]string {
	types := map[string]string{}
	for name, f := range s.Fields {
		types[name] = f.Type
	}
	return types
}

// accepts reports whether a policy reads the same facts as the scheme.
func (s Scheme) accepts(p policy.Policy) bool { return maps.Equal(p.Fields, s.Types()) }
