package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/httpapi"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

// OpenServer keeps health available without any keys. The authenticated
// workspace is opt-in. Replay never receives the provider keys.
func OpenServer(ctx context.Context, c Config) (*http.Server, func(), error) {
	srv := NewServer(c)
	if c.Reviewers == "" && c.Tenant == "" {
		return srv, func() {}, nil
	}
	if c.Mode != httpapi.ModeReplay && c.Mode != httpapi.ModeLive {
		return nil, nil, errors.New("RIPPLE_MODE must be replay or live")
	}
	// Zero turns the schedule off. Faster would burden the official site, and
	// slower could not keep up with a busy day's releases.
	every, err := time.ParseDuration(c.PollInterval)
	if err != nil || every != 0 && (every < 10*time.Minute || every > 2*time.Hour) {
		return nil, nil, errors.New("RIPPLE_POLL_INTERVAL must be 0 or between 10m and 2h")
	}
	var reviewers map[string]string
	if json.Unmarshal([]byte(c.Reviewers), &reviewers) != nil {
		return nil, nil, errors.New("invalid RIPPLE_REVIEWERS")
	}
	var tokens map[string]string
	if c.MCPTokens != "" && json.Unmarshal([]byte(c.MCPTokens), &tokens) != nil {
		return nil, nil, errors.New("invalid RIPPLE_MCP_TOKENS")
	}
	f, err := os.Open(c.Evaluator)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	binary, err := io.ReadAll(io.LimitReader(f, evalrun.MaxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	schemes, err := scheme.Builtin()
	if err != nil {
		return nil, nil, err
	}
	// PM-JAY is the default scheme; reviewers can switch the active scheme
	// at runtime (POST /api/scheme), and the choice persists per workspace.
	selected, err := schemes.Get(scheme.PMJAY)
	if err != nil {
		return nil, nil, err
	}
	h, err := history.Open(ctx, c.PolicyDB)
	if err != nil {
		return nil, nil, err
	}
	db, err := store.Open(ctx, c.OperationsDB)
	if err != nil {
		h.Close()
		return nil, nil, err
	}
	var live httpapi.Live
	if c.Mode == httpapi.ModeLive {
		live = httpapi.Live{OpenCodeAPIKey: c.OpenCodeAPIKey, Sandcovery: c.Sandcovery, PollEvery: every}
	}
	api, err := httpapi.Open(ctx, httpapi.Config{Scheme: selected, Schemes: schemes, Mode: c.Mode, Live: live, DB: db, History: h, Directory: c.DocumentsDir, Tenant: c.Tenant, Reviewers: reviewers, MCPTokens: tokens, Evaluator: binary})
	if err != nil {
		db.Close()
		h.Close()
		return nil, nil, err
	}
	srv.Handler.(*http.ServeMux).Handle("/", api.Handler())
	return srv, func() { api.Close(); db.Close(); h.Close() }, nil
}
