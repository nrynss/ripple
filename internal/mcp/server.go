// Package mcp exposes a narrow set of operations on one authenticated workspace.
// Each server is bound to a reviewer when constructed. Clients cannot select a
// reviewer, request arbitrary HTTP paths or reuse a session for another user.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Case struct {
	RunID  string `json:"run_id" jsonschema:"Preview run identifier from get_impact_preview"`
	CaseID string `json:"case_id" jsonschema:"Synthetic case identifier such as SYN-003"`
}
type Draft struct {
	RunID      string `json:"run_id"`
	CaseID     string `json:"case_id"`
	DecisionID string `json:"decision_id" jsonschema:"Current cleared decision identifier"`
}

// Unavailable explains a missing capability. Its text reaches the client, so it
// must never contain case data, credentials or a provider's reply.
type Unavailable string

func (u Unavailable) Error() string { return string(u) }

// Envelope labels every result with the workspace mode and the scheme that
// was active when the call ran.
type Envelope struct {
	Mode   string `json:"mode"`
	Scheme string `json:"scheme"`
	Result any    `json:"result"`
}

type Read func(context.Context) (any, error)
type Tools struct {
	Schemes, Refresh, Pending, Diff, Impact, Stale, History Read
	Explain                                                 func(context.Context, Case) (any, error)
	Draft                                                   func(context.Context, Draft) (any, error)
}

func register[T any](s *sdk.Server, mode string, scheme func() string, name, description string, interval time.Duration, call func(context.Context, T) (any, error)) {
	var mu sync.Mutex
	var next time.Time
	sdk.AddTool(s, &sdk.Tool{Name: name, Description: description}, func(ctx context.Context, _ *sdk.CallToolRequest, input T) (*sdk.CallToolResult, any, error) {
		if interval > 0 {
			mu.Lock()
			now := time.Now()
			if now.Before(next) {
				mu.Unlock()
				return nil, nil, errors.New("retry after the rate limit")
			}
			next = now.Add(interval)
			mu.Unlock()
		}
		// Label the envelope with the scheme active when the call STARTED: a
		// switch landing while the call runs must not relabel its result.
		active := ""
		if scheme != nil {
			active = scheme()
		}
		value, err := call(ctx, input)
		if err != nil {
			if gap, ok := errors.AsType[Unavailable](err); ok {
				return nil, nil, errors.New(mode + " workspace: " + gap.Error())
			}
			return nil, nil, errors.New("unavailable for this reviewer")
		}
		data, err := json.Marshal(Envelope{mode, active, value})
		if err != nil {
			return nil, nil, errors.New("result unavailable")
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}, nil, nil
	})
}

func Handler(mode string, scheme func() string, t Tools) http.Handler {
	s := sdk.NewServer(&sdk.Implementation{Name: "ripple", Version: "1.0.0"}, nil)
	read := func(name, description string, interval time.Duration, fn Read) {
		register(s, mode, scheme, name, description, interval, func(ctx context.Context, _ struct{}) (any, error) { return fn(ctx) })
	}
	read("list_monitored_schemes", "List schemes with an amendment in this workspace. Every result states the workspace mode.", 0, t.Schemes)
	read("check_for_updates", "Refresh the official release listing and return its documents. Replay mode uses a fixed historical listing.", time.Minute, t.Refresh)
	read("list_pending_amendments", "List pending or blocked candidates for review.", 0, t.Pending)
	read("get_amendment_diff", "Compare the amendment with the approved baseline by clause.", 0, t.Diff)
	read("get_impact_preview", "Read the signed-in reviewer's current impact counts and run ID.", 0, t.Impact)
	read("list_stale_decisions", "List the reviewer's active cases with unresolved holds.", 0, t.Stale)
	read("get_policy_history", "Inspect the baseline and candidate versions and activation status.", 0, t.History)
	register(s, mode, scheme, "explain_case", "Read a single case trace and the supporting evidence.", 0, t.Explain)
	register(s, mode, scheme, "draft_outreach", "Create or reopen a translated draft for a cleared case. Cannot approve or send.", 10*time.Second, t.Draft)
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}
