package app

import (
	"path/filepath"

	"github.com/nrynss/keel/sandbox/sandcovery"
)

// Config belongs to the host. Never log it or pass it to ripple-eval.
type Config struct {
	// Mode is replay or live. A configured workspace must choose one.
	Mode                         string
	Tenant, Reviewers, MCPTokens string
	Addr                         string
	PolicyDB                     string
	OperationsDB                 string
	DocumentsDir                 string
	Evaluator                    string
	OpenCodeAPIKey               string
	PollInterval                 string
	Sandcovery                   sandcovery.Config
}

func FromEnv(getenv func(string) string) Config {
	value := func(key, fallback string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return fallback
	}
	dir := value("RIPPLE_DATA_DIR", "data")
	return Config{
		Mode:   getenv("RIPPLE_MODE"),
		Tenant: getenv("RIPPLE_TENANT"), Reviewers: getenv("RIPPLE_REVIEWERS"),
		MCPTokens:      getenv("RIPPLE_MCP_TOKENS"),
		Addr:           value("RIPPLE_ADDR", "127.0.0.1:8080"),
		PolicyDB:       filepath.Join(dir, "policy.doltlite"),
		OperationsDB:   filepath.Join(dir, "operations.sqlite"),
		DocumentsDir:   filepath.Join(dir, "documents"),
		Evaluator:      value("RIPPLE_EVALUATOR", "./ripple-eval"),
		OpenCodeAPIKey: getenv("OPENCODE_API_KEY"),
		PollInterval:   value("RIPPLE_POLL_INTERVAL", "30m"),
		Sandcovery:     sandcovery.Config{APIKey: getenv("SANDCOVERY_API_KEY")},
	}
}
