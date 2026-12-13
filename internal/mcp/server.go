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

// Tools binds one scheme label and its operations to the same snapshot.
type Tools struct {
	Scheme                                                  string
	Schemes, Refresh, Pending, Diff, Impact, Stale, History Read
	Explain                                                 func(context.Context, Case) (any, error)
	Draft                                                   func(context.Context, Draft) (any, error)
}

func register[T any](s *sdk.Server, mode string, bind func() Tools, name, description string, interval time.Duration, call func(Tools, context.Context, T) (any, error)) {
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
		// Bind once per call. Keep rate limits on the registered tool so
		// switching schemes cannot reset a reviewer's limit.
		tools := bind()
		value, err := call(tools, ctx, input)
		if err != nil {
			if gap, ok := errors.AsType[Unavailable](err); ok {
				return nil, nil, errors.New(mode + " workspace: " + gap.Error())
			}
			return nil, nil, errors.New("unavailable for this reviewer")
		}
		data, err := json.Marshal(Envelope{mode, tools.Scheme, value})
		if err != nil {
			return nil, nil, errors.New("result unavailable")
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}, nil, nil
	})
}

func Handler(mode string, bind func() Tools) http.Handler {
	s := sdk.NewServer(&sdk.Implementation{Name: "ripple", Version: "1.0.0"}, nil)
	read := func(name, description string, interval time.Duration, selectRead func(Tools) Read) {
		register(s, mode, bind, name, description, interval, func(t Tools, ctx context.Context, _ struct{}) (any, error) { return selectRead(t)(ctx) })
	}
	read("list_monitored_schemes", "List schemes with an amendment in this workspace. Every result states the workspace mode.", 0, func(t Tools) Read { return t.Schemes })
	read("check_for_updates", "Refresh the official release listing and return its documents. Replay mode uses a fixed historical listing.", time.Minute, func(t Tools) Read { return t.Refresh })
	read("list_pending_amendments", "List pending or blocked candidates for review.", 0, func(t Tools) Read { return t.Pending })
	read("get_amendment_diff", "Compare the amendment with the approved baseline by clause.", 0, func(t Tools) Read { return t.Diff })
	read("get_impact_preview", "Read the signed-in reviewer's current impact counts and run ID.", 0, func(t Tools) Read { return t.Impact })
	read("list_stale_decisions", "List the reviewer's active cases with unresolved holds.", 0, func(t Tools) Read { return t.Stale })
	read("get_policy_history", "Inspect the baseline and candidate versions and activation status.", 0, func(t Tools) Read { return t.History })
	register(s, mode, bind, "explain_case", "Read a single case trace and the supporting evidence.", 0, func(t Tools, ctx context.Context, input Case) (any, error) { return t.Explain(ctx, input) })
	register(s, mode, bind, "draft_outreach", "Create or reopen a translated draft for a cleared case. Cannot approve or send.", 10*time.Second, func(t Tools, ctx context.Context, input Draft) (any, error) { return t.Draft(ctx, input) })
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}
