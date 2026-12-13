package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
)

const mcpVersion = "2025-06-18"

// Built-in adapters require a complete schema pin, including optional
// properties. A provider with the same tool name cannot inherit this trust.
type toolPin struct {
	server, record, surface, schema string
}

var builtin = map[Provider]toolPin{
	fetchRouter: {"fetchrouter", fetchRecord, fetchSurface, fetchSchema},
	faceabot: {"faceabot-translate", "ag_h4dx35tvccph",
		"87338624e8440b870c00df1181ca1cb592682926ec0ddd6b21585ad090853edc",
		"1d5b4d65e935af2094e42b29b060015e8f13ecfd80a102cfdb2b86aac71fae41"},
}

func (pin toolPin) matches(d declaration) bool {
	var schema map[string]any
	if !d.Annotations.ReadOnlyHint || d.Annotations.DestructiveHint || json.Unmarshal(d.InputSchema, &schema) != nil {
		return false
	}
	b, err := json.Marshal(schema)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(b)) == pin.schema
}

// call corroborates the registry observation with the tool server itself.
// Only locally pinned destinations can be reached. Return local refusal
// reasons, never provider error messages or request details.
func (r Resolver) call(ctx context.Context, s Selection, args map[string]any, result any) string {
	pin, ok := builtin[s.Provider]
	if !ok || pin.record != s.RecordID || pin.surface != s.SurfaceSHA256 || !r.fresh(s.LastOK) || ctx.Err() != nil {
		return "missing or expired approved provider"
	}
	client := &http.Client{Transport: r.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var init struct {
		ProtocolVersion string
		ServerInfo      struct{ Name string }
	}
	if !rpc(ctx, client, s.Endpoint, 1, "initialize", map[string]any{
		"protocolVersion": mcpVersion, "capabilities": struct{}{}, "clientInfo": map[string]string{"name": "ripple", "version": "1"},
	}, &init) || init.ProtocolVersion != mcpVersion || init.ServerInfo.Name != pin.server || !rpc(ctx, client, s.Endpoint, 0, "notifications/initialized", nil, nil) {
		return "tool service unavailable or incompatible"
	}
	var list struct {
		Tools      []declaration
		NextCursor string
	}
	if !rpc(ctx, client, s.Endpoint, 2, "tools/list", struct{}{}, &list) || list.NextCursor != "" {
		return "live tool list unavailable"
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == s.Tool {
			if found || !pin.matches(tool) {
				return "live tool schema changed"
			}
			found = true
		}
	}
	if !found || !r.fresh(s.LastOK) {
		return "missing tool or expired observation"
	}
	if !rpc(ctx, client, s.Endpoint, 3, "tools/call", map[string]any{"name": s.Tool, "arguments": args}, result) {
		return "tool call failed"
	}
	return ""
}

// rpc accepts the pinned stateless JSON response protocol only. Do not
// follow redirects, reconnect streams, replay requests or echo remote errors.
func rpc(ctx context.Context, client *http.Client, endpoint string, id int, method string, params, result any) bool {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != 0 {
		payload["id"] = id
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if method != "initialize" {
		req.Header.Set("MCP-Protocol-Version", mcpVersion)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if id == 0 {
		return resp.StatusCode == http.StatusAccepted
	}
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || err != nil || kind != "application/json" {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(b) > maxBytes {
		return false
	}
	var reply struct {
		JSONRPC       string
		ID            int
		Result, Error json.RawMessage
	}
	return json.Unmarshal(b, &reply) == nil && reply.JSONRPC == "2.0" && reply.ID == id && reply.Error == nil &&
		json.Unmarshal(reply.Result, result) == nil && ctx.Err() == nil
}
