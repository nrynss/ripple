package scheme

import (
	"io/fs"
	"time"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// Ireland is the stable ID of the Irish GP Visit Card (children) scheme.
const Ireland = "ireland"

type ireland struct{}

const (
	irishExcerpt       = "testdata/policy/ireland/doh-release-2023.txt"
	irishExcerptSHA256 = "5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2"
)

func (ireland) Source() monitor.Source { return monitor.Irish }

func (ireland) Instructions(baseline policy.Policy, fields map[string]string) agent.Instructions {
	return agent.Instructions{
		Programme: "Irish GP Visit Card",
		Topic:     "expanding free GP visit cards for children in Ireland",
		Fields:    fields,
		Baseline:  baseline,
		Source:    monitor.Irish,
		Recorded: map[string]agent.Recorded{irishExcerptSHA256: {
			Location: " — opening announcement, first body paragraph", Date: "2023-08-11",
		}},
		// The release counts children eligible under the earlier scheme
		// while excluding "children who hold a medical card". Those
		// children are the established other_route population the
		// baseline already covers, so that exclusion is acknowledged
		// only in its own terminator-delimited sentence (shortened
		// forms such as Dr. excepted); any other exclusion still
		// refuses drafting.
		AcknowledgedExclusions: []string{"hold a medical card"},
	}
}

func (ireland) Recording(files fs.FS) (Recording, error) {
	source, err := fs.ReadFile(files, irishExcerpt)
	if err != nil {
		return Recording{}, err
	}
	if documents.Digest(source) != irishExcerptSHA256 {
		return Recording{}, fs.ErrInvalid
	}
	rule, err := fs.ReadFile(files, "schemes/ireland/new-policy.json")
	if err != nil {
		return Recording{}, err
	}
	clock := func() time.Time { return time.Date(2023, 8, 12, 0, 0, 0, 0, time.UTC) }
	return Recording{Source: source, Rule: rule, Transport: monitor.IrishReplay(source, clock), Clock: clock}, nil
}
