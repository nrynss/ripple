package outreach

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"time"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/discovery"
)

type archive struct{}

func (archive) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/api/v1/search", "/api/v1/agents/demo/status", "/api/v1/agents/demo/tools":
	default:
		return nil, errors.New("unknown replay endpoint")
	}
	data, err := ripple.Replay.ReadFile("testdata/discovery/" + path.Base(req.URL.Path) + ".json")
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

// Replay runs the real resolver with synthetic registry records and a
// deterministic translation adapter. Neither side can contact the network.
func Replay(t Templates) Translator {
	p := discovery.Provider{Capability: discovery.Translate, Handle: "demo", Tool: "translate", Endpoint: "https://translation.example.org/mcp"}
	return Translator{
		Templates: t,
		Resolver:  discovery.Resolver{Trusted: []discovery.Provider{p}, Transport: archive{}, Clock: func() time.Time { return time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC) }},
		Call: func(_ context.Context, selected discovery.Provider, text, target string) (string, error) {
			if selected != p || text != t.Text["en"] || target != t.Language || t.Text[target] == "" {
				return "", errors.New("unsupported replay input")
			}
			return t.Text[target], nil
		},
	}
}
