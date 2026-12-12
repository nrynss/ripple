package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
		"RIPPLE_MODE":        "live",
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
	if cfg.Mode != "live" {
		t.Fatal("mode ignored")
	}
	if cfg.OpenCodeAPIKey != "model-test" || cfg.Sandcovery.APIKey != "sandbox-test" {
		t.Fatal("provider configuration ignored")
	}
}

func TestOpenServerModes(t *testing.T) {
	dir := t.TempDir()
	evaluator := filepath.Join(dir, "ripple-eval")
	if err := os.WriteFile(evaluator, []byte("offline-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	poll := "0" // tests never contact the official site
	open := func(mode, data string) (int, error) {
		env := map[string]string{"RIPPLE_MODE": mode, "RIPPLE_DATA_DIR": data, "RIPPLE_EVALUATOR": evaluator,
			"RIPPLE_TENANT": "tenant", "RIPPLE_REVIEWERS": `{"alice":"synthetic-test-only"}`,
			// Replay must start without passing on keys found in the environment.
			"OPENCODE_API_KEY": "model-test", "RIPPLE_POLL_INTERVAL": poll}
		srv, closeServer, err := OpenServer(t.Context(), FromEnv(func(k string) string { return env[k] }))
		if err != nil {
			return 0, err
		}
		defer closeServer()
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))
		return rec.Code, nil
	}
	if _, err := open("", filepath.Join(dir, "unset")); err == nil {
		t.Fatal("started a workspace without a mode")
	}
	for _, poll = range []string{"1m", "48h", "-1h", "often"} {
		if _, err := open("live", filepath.Join(dir, "unset")); err == nil {
			t.Fatal("accepted poll interval", poll)
		}
	}
	poll = "0"
	for _, mode := range []string{"replay", "live"} {
		data := filepath.Join(dir, mode)
		if err := os.Mkdir(data, 0700); err != nil {
			t.Fatal(err)
		}
		if code, err := open(mode, data); err != nil || code != http.StatusOK {
			t.Fatal(mode, code, err)
		}
	}
	if _, err := open("live", filepath.Join(dir, "replay")); err == nil {
		t.Fatal("mixed live and replay data")
	}
}
