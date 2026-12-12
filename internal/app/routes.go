package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/httpapi"
	"github.com/nrynss/ripple/internal/store"
)

// OpenServer keeps health available without any keys. The authenticated
// workspace is opt-in, and runs entirely against the offline replay provider.
func OpenServer(ctx context.Context, c Config) (*http.Server, func(), error) {
	srv := NewServer(c)
	if c.Reviewers == "" && c.Tenant == "" {
		return srv, func() {}, nil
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
	h, err := history.Open(ctx, c.PolicyDB)
	if err != nil {
		return nil, nil, err
	}
	db, err := store.Open(ctx, c.OperationsDB)
	if err != nil {
		h.Close()
		return nil, nil, err
	}
	api, err := httpapi.Open(ctx, httpapi.Config{DB: db, History: h, Directory: c.DocumentsDir, Tenant: c.Tenant, Reviewers: reviewers, MCPTokens: tokens, Evaluator: binary})
	if err != nil {
		db.Close()
		h.Close()
		return nil, nil, err
	}
	srv.Handler.(*http.ServeMux).Handle("/", api.Handler())
	return srv, func() { api.Close(); db.Close(); h.Close() }, nil
}
