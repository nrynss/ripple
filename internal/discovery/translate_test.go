package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The public tool fixture is the 13 December 2026 input schema and annotations.
// All pages, queries and replies below are local stand-ins.
func TestTranslateTemplate(t *testing.T) {
	data, err := os.ReadFile("testdata/translate_text.json")
	if err != nil {
		t.Fatal(err)
	}
	const english = "Case {{case_id}}."
	const translated = "കേസ് {{case_id}}."
	const endpoint = "https://faceabot.com/tools-mcp/translate"
	const observed = "2026-12-13T00:25:33.038Z"
	for _, tc := range []struct {
		name  string
		posts int
	}{
		{"ok", 4}, {"wrong record", 0}, {"changed surface", 0}, {"registry schema", 0}, {"unsupported language", 0},
		{"stale", 0}, {"redirect", 1}, {"wrong server", 1}, {"expired during list", 3}, {"live schema", 3}, {"not read only", 3},
		{"error", 4}, {"missing structured data", 4}, {"wrong source", 4}, {"wrong target", 4}, {"oversize", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now, _ := time.Parse(time.RFC3339Nano, observed)
			if tc.name == "stale" {
				now = now.Add(25 * time.Hour)
			}
			tool := string(data)
			changed := strings.Replace(tool, "10000", "9999", 1)
			id, surface := builtin[faceabot].record, builtin[faceabot].surface
			if tc.name == "wrong record" {
				id = "ag_impostor"
			}
			if tc.name == "changed surface" {
				surface = strings.Repeat("a", 64)
			}
			posts := 0
			var bodies []string
			r := TranslationResolver(transport(func(req *http.Request) (*http.Response, error) {
				if _, ok := req.Context().Deadline(); !ok || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("missing timeout or leaked credentials")
				}
				reply := func(s string) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(s))}, nil
				}
				switch req.URL.String() {
				case registry + "/search?q=translate&protocol=mcp&limit=5":
					return reply(fmt.Sprintf(`{"results":[{"id":%q,"handle":"faceabot-translate","primaryEndpointUrl":%q,"protocols":["mcp"],"status":"live"}]}`, id, endpoint))
				case registry + "/agents/faceabot-translate/status":
					return reply(fmt.Sprintf(`{"id":%q,"handle":"faceabot-translate","status":"live","lastOkAt":%q,
						"toolSurface":{"endpointId":"ep","hash":%q},
						"endpoints":[{"id":"ep","url":%q,"type":"mcp_streamable_http","auth":{"authRequired":false},"tls":{"chainValid":true,"hostMatches":true}}]}`, id, observed, surface, endpoint))
				case registry + "/agents/faceabot-translate/tools":
					if tc.name == "registry schema" {
						tool = changed
					}
					return reply(fmt.Sprintf(`{"id":%q,"handle":"faceabot-translate","current":{"endpointId":"ep","hash":%q,"tools":[%s]}}`, id, surface, tool))
				case endpoint:
					posts++
				default:
					t.Fatal("unexpected destination")
				}
				var call struct {
					Method string
					Params struct {
						Name      string
						Arguments map[string]string
					}
				}
				raw, readErr := io.ReadAll(req.Body)
				if req.Method != "POST" || readErr != nil || json.Unmarshal(raw, &call) != nil {
					t.Fatal("invalid request")
				}
				bodies = append(bodies, string(raw))
				switch call.Method {
				case "initialize":
					if tc.name == "redirect" {
						return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://untrusted.invalid"}}, Body: http.NoBody}, nil
					}
					name := "faceabot-translate"
					if tc.name == "wrong server" {
						name = "other"
					}
					return reply(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":%q},"protocolVersion":"2025-06-18"}}`, name))
				case "notifications/initialized":
					return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
				case "tools/list":
					switch tc.name {
					case "expired during list":
						now = now.Add(25 * time.Hour)
					case "live schema":
						tool = changed
					case "not read only":
						tool = strings.Replace(tool, `"readOnlyHint": true`, `"readOnlyHint": false`, 1)
					}
					return reply(`{"jsonrpc":"2.0","id":2,"result":{"tools":[` + tool + `]}}`)
				case "tools/call":
					want := map[string]string{"text": english, "source_lang": "en", "target_lang": "ml"}
					if call.Params.Name != "translate_text" || !maps.Equal(call.Params.Arguments, want) {
						t.Fatal("unexpected tool input")
					}
					source, target, text := "en", "ml", translated
					switch tc.name {
					case "missing structured data":
						return reply(`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"untrusted"}]}}`)
					case "wrong source":
						source = "fr"
					case "wrong target":
						target = "de"
					case "oversize":
						text += strings.Repeat("a", 4096)
					}
					return reply(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"result":{"isError":%t,"structuredContent":{"source_lang":%q,"target_lang":%q,"translation":%q}}}`, tc.name == "error", source, target, text))
				default:
					t.Fatal("unexpected method")
				}
				return nil, nil
			}))
			r.Clock = func() time.Time { return now }
			if _, err := r.TranslateTemplate(t.Context(), faceabot, english, "ml"); err == nil || posts != 0 {
				t.Fatal("unverified invocation")
			}
			var text string
			result := r.Use(t.Context(), Translate, func(ctx context.Context, p Provider) error {
				lang := "ml"
				if tc.name == "unsupported language" {
					lang = "fr"
				}
				var err error
				text, err = r.TranslateTemplate(ctx, p, english, lang)
				return err
			})
			if posts != tc.posts {
				t.Fatalf("got %d posts, want %d: %+v", posts, tc.posts, result)
			}
			if tc.name == "ok" {
				if result.Selected == nil || result.Fallback != "" || text != translated {
					t.Fatal(result)
				}
				// No private facts cross the provider boundary: every raw
				// request body carries only the public template, with its
				// {{case_id}} placeholder intact and no case identifier or
				// date of birth anywhere.
				joined := strings.Join(bodies, "\n")
				if !strings.Contains(joined, english) || strings.Contains(joined, "SYN-") || strings.Contains(joined, "1954") {
					t.Fatalf("provider requests leaked case facts: %q", joined)
				}
			} else if result.Fallback != ManualTranslation || text != "" {
				t.Fatal(result)
			}
		})
	}
}
