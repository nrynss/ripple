package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthWithoutCredentials(t *testing.T) {
	cfg := FromEnv(func(string) string { return "" })
	cfg.Addr = "127.0.0.1:0"
	srv := NewServer(cfg)
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln) }()

	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + ln.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || string(body) != "{\"status\":\"ok\"}\n" {
		t.Fatalf("health returned %s %q", res.Status, body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

func TestFromEnv(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"RIPPLE_ADDR":        "localhost:9090",
		"RIPPLE_DATA_DIR":    dir,
		"RIPPLE_EVALUATOR":   "bin/eval",
		"OPENCODE_API_KEY":   "model-test",
		"SANDCOVERY_API_KEY": "sandbox-test",
	}
	cfg := FromEnv(func(k string) string { return env[k] })
	if cfg.Addr != "localhost:9090" || cfg.Evaluator != "bin/eval" ||
		cfg.PolicyDB != filepath.Join(dir, "policy.doltlite") ||
		cfg.OperationsDB != filepath.Join(dir, "operations.sqlite") ||
		cfg.DocumentsDir != filepath.Join(dir, "documents") {
		t.Fatal("address or file configuration ignored")
	}
	if cfg.OpenCodeAPIKey != "model-test" || cfg.Sandcovery.APIKey != "sandbox-test" {
		t.Fatal("provider configuration ignored")
	}
}
