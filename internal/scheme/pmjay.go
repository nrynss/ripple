package scheme

import (
	"io/fs"
	"time"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// PMJAY is the stable ID of India's AB PM-JAY senior expansion.
const PMJAY = "pmjay"

// Builtin registers the schemes compiled into this build.
func Builtin() (Registry, error) {
	senior, err := Load(ripple.Replay, "schemes/pmjay/scheme.json", pmjay{})
	if err != nil {
		return Registry{}, err
	}
	irish, err := Load(ripple.Replay, "schemes/ireland/scheme.json", ireland{})
	if err != nil {
		return Registry{}, err
	}
	return NewRegistry(senior, irish)
}

type pmjay struct{}

func (pmjay) Source() monitor.Source { return monitor.PIB }

const (
	pmjayExcerpt       = "testdata/policy/pib-2069177.txt"
	pmjayExcerptSHA256 = "c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826"
)

func (pmjay) Instructions(baseline policy.Policy, fields map[string]string) agent.Instructions {
	return agent.Instructions{
		Programme: "AB PM-JAY",
		Topic:     "expanding AB PM-JAY health coverage to senior citizens",
		Fields:    fields,
		Baseline:  baseline,
		Source:    monitor.PIB,
		Recorded: map[string]agent.Recorded{pmjayExcerptSHA256: {
			Location: " — Background, paragraph 1, first sentence after the comma", Date: "2024-10-29",
		}},
	}
}

func (pmjay) Recording(files fs.FS) (Recording, error) {
	source, err := fs.ReadFile(files, pmjayExcerpt)
	if err != nil {
		return Recording{}, err
	}
	if documents.Digest(source) != pmjayExcerptSHA256 {
		return Recording{}, fs.ErrInvalid
	}
	rule, err := fs.ReadFile(files, "testdata/rules/new-policy.json")
	if err != nil {
		return Recording{}, err
	}
	clock := func() time.Time { return time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC) }
	return Recording{Source: source, Rule: rule, Transport: monitor.PMJAYReplay(source, clock), Clock: clock}, nil
}
