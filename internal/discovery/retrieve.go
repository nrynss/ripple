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
	"regexp"
	"strings"
	"time"
)

// Review the directory AND the provider's live declaration before changing
// these pins. The schema digest covers the entire inputSchema, including
// optional properties, serialized with encoding/json in sorted key order.
const (
	fetchRecord     = "ag_stduarpp6zzg"
	fetchSurface    = "d895021d84cb0cd94a3c532948211318c31f8a16c8e1e40199e6f6ff6d6d041f"
	fetchSchema     = "fafe5a0213d51e50702e471bf3167db32cdb23c66351f8b2aa3634990a277b96"
	fetchProtocol   = "2025-06-18"
	minPassageWords = 32

	// IrishOrderURL is the official print view cited by the Irish fixture.
	IrishOrderURL = "https://www.irishstatutebook.ie/eli/2023/si/401/made/en/print"
)

var fetchRouter = Provider{Retrieve, "fetch-router", "https://fetchrouter.dev/mcp", "fetch_page"}
var pibURL = regexp.MustCompile(`^https://www\.pib\.gov\.in/PressReleasePage\.aspx\?PRID=[0-9]{1,12}&lang=1&reg=3$`)

// Keep anchor text without visiting any link in the response.
var inlineLink = regexp.MustCompile(`\[([^\[\]\n]+)\]\(https?://[^()\s]+\)`)

func verifiedDeclaration(d declaration) bool {
	var schema map[string]any
	if d.Name != fetchRouter.Tool || !d.Annotations.ReadOnlyHint || d.Annotations.DestructiveHint ||
		json.Unmarshal(d.InputSchema, &schema) != nil {
		return false
	}
	b, err := json.Marshal(schema)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(b)) == fetchSchema
}

// VerifyRelease corroborates a passage from an independently archived official
// release. Only the canonical URL is sent. Never use third-party content to
// draft an amendment or replace the official archive.
func (r Resolver) VerifyRelease(ctx context.Context, officialURL, officialText string) Result {
	words := strings.Fields(officialText)
	if (officialURL != IrishOrderURL && !pibURL.MatchString(officialURL)) || len(words) < minPassageWords {
		return Result{Fallback: DirectRetrieval, Attempts: []Attempt{{Reason: "official release or passage unavailable"}}}
	}
	r.Trusted = []Provider{fetchRouter}
	out := r.Resolve(ctx, Retrieve)
	if out.Selected == nil {
		return out
	}
	refuse := func(reason string) Result {
		out.Attempts = append(out.Attempts, Attempt{fetchRouter.Handle, reason})
		out.Fallback = DirectRetrieval
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := http.Client{Transport: r.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var init struct {
		ProtocolVersion string
		ServerInfo      struct{ Name string }
	}
	if !rpc(ctx, &client, 1, "initialize", map[string]any{
		"protocolVersion": fetchProtocol, "capabilities": struct{}{}, "clientInfo": map[string]string{"name": "ripple", "version": "1"},
	}, &init) || init.ProtocolVersion != fetchProtocol || init.ServerInfo.Name != "fetchrouter" ||
		!rpc(ctx, &client, 0, "notifications/initialized", nil, nil) {
		return refuse("retrieval service unavailable or incompatible")
	}
	var list struct {
		Tools      []declaration
		NextCursor string
	}
	if !rpc(ctx, &client, 2, "tools/list", struct{}{}, &list) || list.NextCursor != "" {
		return refuse("live tool list unavailable")
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == fetchRouter.Tool {
			if found || !verifiedDeclaration(tool) {
				return refuse("live retrieval schema changed")
			}
			found = true
		}
	}
	if !found || !r.fresh(out.Selected.LastOK) {
		return refuse("missing tool or expired observation")
	}
	var reply struct {
		IsError bool
		Content []struct{ Type, Text string }
	}
	if !rpc(ctx, &client, 3, "tools/call", map[string]any{
		"name":      fetchRouter.Tool,
		"arguments": map[string]any{"url": officialURL, "mode": "markdown", "max_cost": 1},
	}, &reply) || reply.IsError || len(reply.Content) != 1 || reply.Content[0].Type != "text" {
		return refuse("retrieval tool call failed")
	}
	// Fetch Router prefixes the returned Markdown with the final URL and
	// usage metadata. Exclude that line from evidence and reject redirects.
	meta, page, ok := strings.Cut(reply.Content[0].Text, "\n")
	if !ok || !strings.HasPrefix(meta, "<!-- fetched "+officialURL+" via ") || !strings.HasSuffix(meta, " -->") {
		return refuse("unconfirmed retrieval destination")
	}
	plain := inlineLink.ReplaceAllString(page, "$1")
	normalized := " " + strings.Join(strings.Fields(strings.ReplaceAll(plain, "**", "")), " ") + " "
	passageWords := minPassageWords
	if officialURL == IrishOrderURL {
		// The Irish evidence cites a single clause. Match the full quotation.
		passageWords = len(words)
	}
	// Compare bounded, whole-word runs. Formatting or truncation may prevent
	// a match, in which case the original official source remains authoritative.
	for i := 0; i+passageWords <= len(words) && i < 8*passageWords; i += passageWords {
		passage := strings.Join(words[i:i+passageWords], " ")
		if strings.Contains(normalized, " "+passage+" ") && ctx.Err() == nil {
			out.MatchSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(passage)))
			out.RetrievedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(page)))
			out.MatchedWords = passageWords
			return out
		}
	}
	return refuse("retrieved text did not corroborate official passage")
}

// rpc accepts the pinned stateless JSON response protocol only. Do not
// follow redirects, reconnect streams, replay requests or echo remote errors.
func rpc(ctx context.Context, client *http.Client, id int, method string, params, result any) bool {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != 0 {
		payload["id"] = id
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fetchRouter.Endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if method != "initialize" {
		req.Header.Set("MCP-Protocol-Version", fetchProtocol)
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
