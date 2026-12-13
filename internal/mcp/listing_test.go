package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
)

// Only the approved public fields and tool descriptions belong in Wellknown.
// Never copy schemas (which can contain examples), reviewer data or results.
func TestWellknownManifest(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	Handler("replay", func() Tools { return Tools{} }).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list returned %d", rec.Code)
	}
	type skill struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	var reply struct {
		Result struct {
			Tools      []skill
			NextCursor string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	tools := reply.Result.Tools
	if len(tools) != 9 || reply.Result.NextCursor != "" {
		t.Fatal("expected exactly nine tools in the replay server")
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })

	// Compare compact JSON to reject duplicate keys and extra metadata.
	// Do not print a rejected manifest, even in a test failure.
	allowed := `{"manifest":{
		"name":"Ripple Policy Review",
		"kind":"mcp_server",
		"summary":"Authenticated reviewers can compare benefits policy changes, inspect synthetic cases and prepare translated drafts in a historical replay. Tools cannot approve decisions, clear holds or send messages.",
		"protocols":["mcp"],
		"endpoints":[{"url":"https://ripple.nryn.dev/mcp","type":"mcp_streamable_http","auth":"bearer"}],
		"skills":`
	skills, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../deploy/wellknown.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want bytes.Buffer
	if json.Compact(&want, []byte(allowed+string(skills)+"}}")) != nil || json.Compact(&got, data) != nil || !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("review the public manifest against the approved metadata and replay tool descriptions")
	}
}
