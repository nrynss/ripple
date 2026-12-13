package discovery

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const pibRelease = "https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3"
const govRelease = "https://www.gov.ie/en/department-of-health/press-releases/minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7/"
const passage = "For this synthetic test only the government announces that every older resident of the district may apply for a card by visiting a local health centre and signing the form from the first day of August."

func TestPublicEvidenceOnly(t *testing.T) {
	r := Resolver{Transport: transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid URL or insufficient text escaped")
		return nil, nil
	})}
	for _, url := range []string{
		"https://example.org/", pibRelease + "&token=secret", IrishOrderURL + "/",
		strings.Replace(pibRelease, "2069177", "SYN-003", 1),
		strings.Replace(pibRelease, "pib.gov.in", "pib.gov.in.example", 1),
		// Near-miss gov.ie shapes are refused before any transport call:
		// plain http, another host, a missing trailing slash, an uppercase
		// slug, a query string, the department index with no slug, another
		// department, and a slug with an empty hyphen segment.
		"http://www.gov.ie/en/department-of-health/press-releases/minister-for-health/",
		"https://www.gov.ie.example/en/department-of-health/press-releases/minister-for-health/",
		strings.TrimSuffix(govRelease, "/"),
		strings.Replace(govRelease, "minister-for-health", "Minister-For-Health", 1),
		govRelease + "?token=secret",
		"https://www.gov.ie/en/department-of-health/press-releases/",
		"https://www.gov.ie/en/department-of-education/press-releases/minister-for-health/",
		strings.Replace(govRelease, "minister-for-health", "minister--for-health", 1),
		"https://www.gov.ie/en/department-of-health/press-releases/" + strings.Repeat("a", 201) + "/",
	} {
		if r.VerifyRelease(t.Context(), url, passage).Fallback != DirectRetrieval {
			t.Fatal(url)
		}
	}
	if r.VerifyRelease(t.Context(), pibRelease, "short").Fallback != DirectRetrieval {
		t.Fatal("short passage")
	}
}

// The fixture retains the 13 December 2026 public schema and annotations
// from Wellknown. Everything else, including the retrieved copy, is synthetic.
func TestVerifyRelease(t *testing.T) {
	fixture, err := os.ReadFile("testdata/fetch_page.json")
	if err != nil {
		t.Fatal(err)
	}
	const lastOK = "2026-12-13T00:25:31.622Z"
	at, _ := time.Parse(time.RFC3339Nano, lastOK)
	for _, tc := range []struct {
		name                 string
		wantPosts, wantWords int
	}{
		{"Ireland", 4, len(strings.Fields(passage))}, {"PIB", 4, 32}, {"gov.ie", 4, 32},
		{"changed record", 0, 0}, {"changed surface", 0, 0}, {"changed registry schema", 0, 0},
		{"stale", 0, 0}, {"redirect", 1, 0}, {"wrong server", 1, 0},
		{"expired during list", 3, 0}, {"changed live schema", 3, 0}, {"duplicate tool", 3, 0},
		{"error", 4, 0}, {"wrong reply ID", 4, 0}, {"oversize", 4, 0}, {"other URL", 4, 0}, {"other final word", 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := at
			url := IrishOrderURL
			if tc.name == "PIB" {
				url = pibRelease
			}
			if tc.name == "gov.ie" {
				url = govRelease
			}
			posts := 0
			id, surface := fetchRecord, fetchSurface
			if tc.name == "changed record" {
				id = "ag_impostor"
			}
			if tc.name == "changed surface" {
				surface = strings.Repeat("1", 64)
			}
			if tc.name == "stale" {
				now = now.Add(25 * time.Hour)
			}
			tool := string(fixture)
			changed := strings.Replace(tool, `"maximum": 25`, `"maximum": 24`, 1)
			page := "\n" + strings.Replace(passage, "district", "[district](https://example.org/)", 1)
			r := Resolver{Clock: func() time.Time { return now }, Transport: transport(func(req *http.Request) (*http.Response, error) {
				if _, ok := req.Context().Deadline(); !ok {
					t.Fatal("missing timeout")
				}
				reply := func(s string) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(s))}, nil
				}
				switch req.URL.String() {
				case registry + "/search?q=fetch&protocol=mcp&limit=5":
					return reply(fmt.Sprintf(`{"results":[{"id":%q,"handle":"fetch-router","status":"live","protocols":["mcp"],"primaryEndpointUrl":%q}]}`, id, fetchRouter.Endpoint))
				case registry + "/agents/fetch-router/status":
					return reply(fmt.Sprintf(`{"id":%q,"handle":"fetch-router","status":"live","lastOkAt":%q,
						"toolSurface":{"endpointId":"ep","hash":%q},
						"endpoints":[{"id":"ep","url":%q,"type":"mcp_streamable_http","auth":{"authRequired":false},"tls":{"chainValid":true,"hostMatches":true}}]}`, id, lastOK, surface, fetchRouter.Endpoint))
				case registry + "/agents/fetch-router/tools":
					if tc.name == "changed registry schema" {
						tool = changed
					}
					return reply(fmt.Sprintf(`{"id":%q,"handle":"fetch-router","current":{"endpointId":"ep","hash":%q,"tools":[%s]}}`, id, surface, tool))
				case fetchRouter.Endpoint:
					posts++
				default:
					t.Fatalf("unexpected destination %s", req.URL)
				}
				if req.Method != http.MethodPost || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("unexpected credentials or method")
				}
				body, err := io.ReadAll(req.Body)
				if err != nil || strings.Contains(string(body), "district") {
					t.Fatal("invalid request")
				}
				var call struct {
					Method string
					Params struct {
						Name      string
						Arguments map[string]any
					}
				}
				if json.Unmarshal(body, &call) != nil {
					t.Fatal("bad RPC")
				}
				switch call.Method {
				case "initialize":
					if tc.name == "redirect" {
						return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://other.invalid/"}}, Body: http.NoBody}, nil
					}
					server := "fetchrouter"
					if tc.name == "wrong server" {
						server = "other"
					}
					return reply(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":%q},"protocolVersion":"2025-06-18"}}`, server))
				case "notifications/initialized":
					return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
				case "tools/list":
					switch tc.name {
					case "expired during list":
						now = now.Add(25 * time.Hour)
					case "changed live schema":
						tool = changed
					case "duplicate tool":
						tool += "," + tool
					}
					return reply(`{"jsonrpc":"2.0","id":2,"result":{"tools":[` + tool + `]}}`)
				case "tools/call":
					args := call.Params.Arguments
					if call.Params.Name != "fetch_page" || len(args) != 3 || args["url"] != url || args["mode"] != "markdown" || args["max_cost"] != float64(1) {
						t.Fatal("unexpected tool input")
					}
					address, rid := url, 3
					switch tc.name {
					case "wrong reply ID":
						rid = 2
					case "oversize":
						page += strings.Repeat(" ", maxBytes)
					case "other URL":
						address = "https://example.org/"
					case "other final word":
						page = strings.Replace(page, "August.", "December.", 1)
					}
					return reply(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"isError":%t,"content":[{"type":"text","text":%q}]}}`, rid, tc.name == "error", "<!-- fetched "+address+" via direct -->\n"+page))
				default:
					t.Fatal("unexpected RPC")
				}
				return nil, nil
			})}
			got := r.VerifyRelease(t.Context(), url, passage)
			if posts != tc.wantPosts || got.MatchedWords != tc.wantWords {
				t.Fatalf("posts=%d result=%+v", posts, got)
			}
			if tc.wantWords == 0 {
				if got.Fallback != DirectRetrieval || got.MatchSHA256 != "" || got.RetrievedSHA256 != "" {
					t.Fatal(got)
				}
				return
			}
			match := strings.Join(strings.Fields(passage)[:tc.wantWords], " ")
			if got.Fallback != "" || got.Selected == nil || got.MatchSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(match))) || got.RetrievedSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(page))) {
				t.Fatal(got)
			}
		})
	}
}
