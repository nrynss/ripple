// Package scheme loads the programmes that Ripple can review. A scheme is a
// manifest and data files. Only its official source and prompts need code, in
// an Adapter. The offline evaluator never imports this package.
package scheme

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/policy"
)

// Adapter is the code that one scheme supplies.
type Adapter interface {
	// Instructions for drafting an amendment from an official release.
	Instructions(baseline policy.Policy, fields map[string]string) agent.Instructions
	// Recording is the archived release that an offline replay reads.
	Recording(files fs.FS) (Recording, error)
	// Source is the official publisher the monitor polls for this scheme.
	Source() monitor.Source
}

// Guidance is reviewer-facing follow-up advice for one case: why a family
// needs registration guidance, or why an existing card continues. It is
// derived from the case's documented facts only and never changes the
// eligibility verdict. FollowUp is one of register, extended, none or
// unclear, as labelled by the scheme that supplies it.
type Guidance struct {
	FollowUp  string `json:"follow_up"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Link      string `json:"link,omitempty"`
	LinkLabel string `json:"link_label,omitempty"`
}

// GuidanceAdapter is optional. A scheme whose adapter implements it can
// explain, in its own locale resources, the follow-up a reviewer owes a
// family. Schemes without it (PM-JAY today) return ok=false and show no
// guidance panel; their guidance remains the outreach template and traces.
type GuidanceAdapter interface {
	Guidance(facts map[string]any, evaluationDate string) (Guidance, bool)
}

type Recording struct {
	Source    []byte // the archived official bytes
	Rule      []byte // the reviewed amendment drafted from them
	Transport http.RoundTripper
	Clock     func() time.Time
}

// Scheme is a validated bundle. Manifest holds the exact bytes of scheme.json,
// which every run and approval pins.
type Scheme struct {
	evalrun.Scheme
	Manifest       []byte
	Baseline       policy.Policy
	Tests, Cases   []byte
	Evidence       [][]byte
	EvaluationDate string
	Templates      outreach.Templates
	Adapter        Adapter
	files          fs.FS
}

// Load reads a bundle and refuses it unless every part agrees with the
// manifest. adapter may be nil for a scheme that is only evaluated offline.
func Load(files fs.FS, manifest string, adapter Adapter) (Scheme, error) {
	fail := func(err error) (Scheme, error) { return Scheme{}, fmt.Errorf("scheme %s: %w", manifest, err) }
	raw, err := fs.ReadFile(files, manifest)
	if err != nil {
		return fail(err)
	}
	s := Scheme{Manifest: raw, Adapter: adapter, files: files}
	if s.Scheme, err = evalrun.ParseScheme(raw); err != nil {
		return fail(err)
	}
	if s.Tests, err = fs.ReadFile(files, s.Files.Tests); err != nil {
		return fail(err)
	}
	if documents.Digest(s.Tests) != s.SuiteSHA256 {
		return fail(errors.New("the tests are not the reviewed suite"))
	}
	if s.Cases, err = fs.ReadFile(files, s.Files.Cases); err != nil {
		return fail(err)
	}
	baseline, err := fs.ReadFile(files, s.Files.Baseline)
	if err != nil {
		return fail(err)
	}
	if s.Baseline, err = policy.Parse(baseline); err != nil {
		return fail(err)
	}
	if s.EvaluationDate, err = evalrun.Check(evalrun.Inputs{
		evalrun.SchemeFile: raw, evalrun.TestsFile: s.Tests, evalrun.CasesFile: s.Cases,
		evalrun.OldPolicyFile: baseline, evalrun.NewPolicyFile: baseline,
	}); err != nil {
		return fail(err)
	}
	for _, path := range s.Files.Evidence {
		source, err := fs.ReadFile(files, path)
		if err != nil {
			return fail(err)
		}
		s.Evidence = append(s.Evidence, source)
	}
	for id, e := range s.Baseline.Evidence {
		if !s.quotes(e) {
			return fail(fmt.Errorf("baseline clause %s is not quoted from the listed evidence", id))
		}
	}
	s.Templates = outreach.Templates{Language: s.Outreach.Language, Text: map[string]string{}}
	for language, path := range s.Outreach.Locales {
		text, err := fs.ReadFile(files, path)
		if err != nil {
			return fail(err)
		}
		s.Templates.Text[language] = strings.TrimSpace(string(text))
	}
	if err := s.Templates.Check(); err != nil {
		return fail(err)
	}
	return s, nil
}

func (s Scheme) quotes(e policy.Evidence) bool {
	for _, source := range s.Evidence {
		if documents.Digest(source) == e.SourceSHA256 && strings.Contains(string(source), e.Passage) {
			return true
		}
	}
	return false
}

// Established reports whether a passage belongs to the earlier rule.
func (s Scheme) Established(e policy.Evidence) bool {
	for _, known := range s.Baseline.Evidence {
		if e == known {
			return true
		}
	}
	return false
}

func (s Scheme) Instructions() agent.Instructions {
	return s.Adapter.Instructions(s.Baseline, s.Types())
}

func (s Scheme) Recording() (Recording, error) { return s.Adapter.Recording(s.files) }

// Guidance returns the adapter's reviewer guidance for one case's facts at
// this scheme's evaluation date, or ok=false when the adapter supplies none.
func (s Scheme) Guidance(facts map[string]any) (Guidance, bool) {
	adapter, ok := s.Adapter.(GuidanceAdapter)
	if !ok {
		return Guidance{}, false
	}
	return adapter.Guidance(facts, s.EvaluationDate)
}

// Source routes monitoring to this scheme's official source. A scheme
// loaded only for offline evaluation has no adapter and no source to poll;
// the PIB default below exists for those offline/eval-only schemes.
// Production httpapi.Open refuses a scheme without an adapter, so workspace
// routing never silently falls back to PIB.
func (s Scheme) Source() monitor.Source {
	if s.Adapter == nil {
		return monitor.PIB
	}
	return s.Adapter.Source()
}

// Registry finds a scheme by its stable ID.
type Registry struct{ schemes map[string]Scheme }

func NewRegistry(schemes ...Scheme) (Registry, error) {
	r := Registry{map[string]Scheme{}}
	for _, s := range schemes {
		if s.ID == "" || len(s.Manifest) == 0 {
			return Registry{}, errors.New("scheme: not loaded")
		}
		if _, found := r.schemes[s.ID]; found {
			return Registry{}, errors.New("scheme: duplicate ID " + s.ID)
		}
		r.schemes[s.ID] = s
	}
	return r, nil
}

// List returns every registered scheme sorted by ID, deterministically for
// APIs and tests.
func (r Registry) List() []Scheme {
	ids := make([]string, 0, len(r.schemes))
	for id := range r.schemes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]Scheme, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.schemes[id])
	}
	return out
}

func (r Registry) Get(id string) (Scheme, error) {
	s, ok := r.schemes[id]
	if !ok {
		return Scheme{}, fmt.Errorf("scheme: unknown ID %q", id)
	}
	return s, nil
}
