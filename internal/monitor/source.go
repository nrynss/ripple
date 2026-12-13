package monitor

import (
	"strings"
	"time"

	"github.com/nrynss/ripple/internal/documents"
)

// Source is one official publisher behind the shared monitor. Origin
// restrictions, listing parsing and canonical extraction stay local to it.
// Implementations are the PIB and Irish singletons below; treat them as
// read-only.
type Source interface {
	Name() string
	Listing() string
	DocumentURL(id string) (string, error)
	IDs(body []byte) ([]string, error)
	Passage(id string, body []byte, historical bool) (string, time.Time, error)
	Canonical(id, url string) bool
	UserAgent() string // "" uses the Go default
	HTTP1Only() bool   // the source's WAF challenges Go HTTP/2 clients
}

// PIB is the Press Information Bureau source. It delegates to the PIB
// helpers in pib.go so its behaviour is unchanged.
var PIB Source = pibSource{}

type pibSource struct{}

func (pibSource) Name() string      { return "PIB" }
func (pibSource) Listing() string   { return listing }
func (pibSource) UserAgent() string { return "" }
func (pibSource) HTTP1Only() bool   { return false }

func (pibSource) DocumentURL(id string) (string, error) {
	if !prid.MatchString(id) {
		return "", errExtract
	}
	return release(id), nil
}

func (pibSource) IDs(body []byte) ([]string, error) { return releases(body) }

func (pibSource) Passage(id string, body []byte, historical bool) (string, time.Time, error) {
	if historical && id == launchID && documents.Digest(body) == excerptSHA256 {
		return strings.TrimSpace(string(body)), launch, nil
	}
	return extract(body)
}

func (s pibSource) Canonical(id, url string) bool {
	canonical, err := s.DocumentURL(id)
	return err == nil && canonical == url
}

// replayTransport is implemented by fixture transports that serve one
// pinned source's replay. Their source must match the monitor's.
type replayTransport interface {
	replaySource() Source
}
