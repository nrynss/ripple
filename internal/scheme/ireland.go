package scheme

import (
	"errors"
	"io/fs"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// Ireland is the stable ID for the Irish manifest arriving in T9.4 (#67).
// The adapter is ready now; registration in Builtin waits for that bundle.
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
	// No reviewed Irish rule exists yet; monitor-level replay is covered
	// by monitor.IrishReplay tests until #67 supplies the bundle.
	return Recording{}, errors.New("scheme ireland: the reviewed Irish rule is pending T9.4 (#67)")
}
