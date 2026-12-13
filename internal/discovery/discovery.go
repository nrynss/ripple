// Package discovery resolves anonymous MCP tools through Wellknown. Registry
// contents are evidence only. A local allowlist binds each adapter to one
// capability, agent, tool and exact endpoint.
package discovery

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Capability string

const (
	Translate         Capability = "translate"
	Retrieve          Capability = "fetch"
	ManualTranslation            = "manual_translation"
	DirectRetrieval              = "direct_official_retrieval"
	registry                     = "https://wellknown.network/api/v1"
	maxResults                   = 5
	maxBytes                     = 1 << 20
)

type Provider struct {
	Capability             Capability
	Handle, Endpoint, Tool string
}

type Resolver struct {
	Trusted []Provider
	// Transport is a credential-free transport for registry and tool requests. Nil uses net/http.
	Transport http.RoundTripper
	// Clock checks the age of registry observations. Nil uses time.Now.
	Clock func() time.Time
}

// Wellknown's live window includes a successful check exactly 24 hours ago.
func (r Resolver) fresh(lastOK time.Time) bool {
	now := r.Clock
	if now == nil {
		now = time.Now
	}
	age := now().Sub(lastOK)
	return !lastOK.IsZero() && age >= 0 && age <= 24*time.Hour
}

type Attempt struct {
	Handle string
	Reason string
}

type Selection struct {
	Provider
	RecordID, SurfaceSHA256 string
	LastOK                  time.Time
}

type Result struct {
	Selected *Selection
	Attempts []Attempt
	// Nonempty when the caller must take the local fallback, including
	// when a selected tool failed. A failed call is never retried.
	Fallback string

	// Populated only for a verified public passage. No external text leaves the adapter.
	MatchSHA256, RetrievedSHA256 string
	MatchedWords                 int
}

type candidate struct {
	ID, Handle, Status, PrimaryEndpointURL string
	Protocols                              []string
}

type status struct {
	ID, Handle, Status string
	LastOKAt           time.Time
	ToolSurface        struct{ EndpointID, Hash string }
	Endpoints          []struct {
		ID, URL, Type string
		Auth          struct{ AuthRequired *bool }
		TLS           struct{ ChainValid, HostMatches bool }
	}
}

type declaration struct {
	Name        string
	InputSchema json.RawMessage
	Annotations struct{ DestructiveHint, ReadOnlyHint bool }
}

type tools struct {
	ID, Handle string
	Current    struct {
		EndpointID, Hash string
		Tools            []declaration
	}
}

var handlePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

func (r Resolver) trusted(cap Capability, c candidate) (Provider, bool) {
	u, err := url.Parse(c.PrimaryEndpointURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || net.ParseIP(u.Hostname()) != nil || !strings.Contains(u.Hostname(), ".") {
		return Provider{}, false
	}
	for _, p := range r.Trusted {
		if p.Capability == cap && p.Handle == c.Handle && p.Endpoint == c.PrimaryEndpointURL && p.Tool != "" {
			return p, true
		}
	}
	return Provider{}, false
}

// Resolve only contacts Wellknown. The search contains no application data.
func (r Resolver) Resolve(ctx context.Context, cap Capability) Result {
	var out Result
	switch cap {
	case Translate:
		out.Fallback = ManualTranslation
	case Retrieve:
		out.Fallback = DirectRetrieval
	default:
		return Result{Fallback: "unsupported", Attempts: []Attempt{{Reason: "unsupported capability"}}}
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	client := &http.Client{Transport: r.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var search struct{ Results []candidate }
	if err := get(ctx, client, "/search?q="+string(cap)+"&protocol=mcp&limit=5", &search); err != nil {
		out.Attempts = append(out.Attempts, Attempt{Reason: failure(err)})
		return out
	}
	if len(search.Results) == 0 {
		out.Attempts = append(out.Attempts, Attempt{Reason: "no candidates"})
	}
	for _, c := range search.Results[:min(maxResults, len(search.Results))] {
		if !handlePattern.MatchString(c.Handle) || !handlePattern.MatchString(c.ID) {
			out.Attempts = append(out.Attempts, Attempt{Reason: "invalid registry identity"})
			continue
		}
		sel, reason := r.inspect(ctx, client, cap, c)
		out.Attempts = append(out.Attempts, Attempt{c.Handle, reason})
		if sel != nil {
			out.Selected = sel
			out.Fallback = ""
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	return out
}

type selectionKey struct{}

// Use runs a locally supplied adapter once after successful discovery. The
// adapter must honor ctx and send only an official URL or an unfilled public
// template. Never use a request-scoped HTTP client or forward its headers.
func (r Resolver) Use(ctx context.Context, cap Capability, invoke func(context.Context, Provider) error) Result {
	out := r.Resolve(ctx, cap)
	if out.Selected == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Bind the verified observation to this invocation only. A provider
	// name alone is insufficient to use a built-in translator.
	ctx = context.WithValue(ctx, selectionKey{}, *out.Selected)
	if invoke == nil || ctx.Err() != nil || invoke(ctx, out.Selected.Provider) != nil || ctx.Err() != nil {
		out.Fallback = DirectRetrieval
		if cap == Translate {
			out.Fallback = ManualTranslation
		}
		out.Attempts = append(out.Attempts, Attempt{out.Selected.Handle, "tool call failed"})
	}
	return out
}

func (r Resolver) inspect(ctx context.Context, client *http.Client, cap Capability, c candidate) (*Selection, string) {
	if c.Status != "live" || !slices.Contains(c.Protocols, "mcp") {
		return nil, "unavailable"
	}
	p, ok := r.trusted(cap, c)
	if !ok {
		return nil, "unapproved destination"
	}
	base := "/agents/" + c.Handle
	var s status
	if err := get(ctx, client, base+"/status", &s); err != nil {
		return nil, failure(err)
	}
	if s.ID != c.ID || s.Handle != c.Handle || s.Status != "live" {
		return nil, "no matching live observation"
	}
	if !r.fresh(s.LastOKAt) {
		return nil, "observation outside live window"
	}
	trustedEndpoint := false
	for _, ep := range s.Endpoints {
		if ep.ID != "" && ep.ID == s.ToolSurface.EndpointID && ep.URL == p.Endpoint && ep.Type == "mcp_streamable_http" && ep.TLS.ChainValid && ep.TLS.HostMatches && ep.Auth.AuthRequired != nil && !*ep.Auth.AuthRequired {
			trustedEndpoint = true
		}
	}
	if !trustedEndpoint {
		return nil, "missing verified anonymous HTTPS endpoint"
	}
	var t tools
	if err := get(ctx, client, base+"/tools", &t); err != nil {
		return nil, failure(err)
	}
	digest, err := hex.DecodeString(t.Current.Hash)
	if err != nil || len(digest) != 32 || t.ID != c.ID || t.Handle != c.Handle || t.Current.EndpointID != s.ToolSurface.EndpointID || t.Current.Hash != s.ToolSurface.Hash {
		return nil, "tool evidence mismatch"
	}
	found := false
	for _, tool := range t.Current.Tools {
		if tool.Name != p.Tool {
			continue
		}
		if found || tool.Annotations.DestructiveHint {
			return nil, "incompatible tool declaration"
		}
		if pin, pinned := builtin[p]; pinned {
			if c.ID != pin.record || t.Current.Hash != pin.surface || !pin.matches(tool) {
				return nil, "provider identity, surface or schema changed"
			}
		} else if !compatible(cap, tool.InputSchema) {
			return nil, "incompatible tool declaration"
		}
		found = true
	}
	if !found {
		return nil, "missing tool"
	}
	// Status may expire while fetching the tool declaration.
	if !r.fresh(s.LastOKAt) {
		return nil, "observation outside live window"
	}
	return &Selection{p, c.ID, t.Current.Hash, s.LastOKAt}, "live approved endpoint and compatible schema"
}

func failure(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "registry timeout"
	}
	return "registry unavailable or malformed"
}

func get(ctx context.Context, client *http.Client, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, registry+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("registry status")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxBytes {
		return errors.New("registry size")
	}
	return json.Unmarshal(data, dst)
}
