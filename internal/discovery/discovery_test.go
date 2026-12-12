package discovery

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fixture(t *testing.T, cap Capability, from, to string) Resolver {
	t.Helper()
	p := Provider{cap, "demo", "https://translation.example.org/mcp", string(cap)}
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	return Resolver{Trusted: []Provider{p}, Clock: func() time.Time { return now }, Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.Body != nil || len(req.Header) != 1 || req.Header.Get("Accept") != "application/json" {
			t.Fatalf("unexpected registry request")
		}
		if _, ok := req.Context().Deadline(); !ok {
			t.Fatal("unbounded request")
		}
		var name string
		switch req.URL.String() {
		case registry + "/search?q=" + string(cap) + "&protocol=mcp&limit=5":
			name = "search"
		case registry + "/agents/demo/status":
			name = "status"
		case registry + "/agents/demo/tools":
			name = "tools"
		default:
			t.Fatalf("unexpected destination %q", req.URL)
		}
		b, err := os.ReadFile("../../testdata/discovery/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		data := strings.ReplaceAll(string(b), from, to)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
}

func TestDiscovery(t *testing.T) {
	for _, cap := range []Capability{Translate, Retrieve} {
		r := fixture(t, cap, "", "")
		calls := 0
		result := r.Use(t.Context(), cap, func(ctx context.Context, p Provider) error {
			calls++
			if _, ok := ctx.Deadline(); !ok || p != r.Trusted[0] {
				t.Fatal("unexpected adapter invocation")
			}
			return nil
		})
		if calls != 1 || result.Selected == nil || result.Fallback != "" || result.Selected.RecordID != "ag_demo" || len(result.Selected.SurfaceSHA256) != 64 || result.Selected.LastOK.IsZero() || len(result.Attempts) != 3 || result.Attempts[0].Reason != "unavailable" || result.Attempts[1].Reason != "unapproved destination" {
			t.Fatalf("unexpected result %+v", result)
		}
	}
}

func TestLiveWindow(t *testing.T) {
	observed := time.Date(2026, 12, 12, 12, 28, 3, 638000000, time.UTC)
	for _, tc := range []struct {
		name         string
		age, elapsed time.Duration
		allowed      bool
	}{
		{"future", -time.Nanosecond, 0, false},
		{"now", 0, 0, true},
		{"boundary", 24 * time.Hour, 0, true},
		{"expired", 24*time.Hour + time.Nanosecond, 0, false},
		{"expires during lookup", 24 * time.Hour, time.Nanosecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := fixture(t, Translate, "", "")
			now := observed.Add(tc.age)
			r.Clock = func() time.Time {
				current := now
				now = now.Add(tc.elapsed)
				return current
			}
			calls := 0
			got := r.Use(t.Context(), Translate, func(context.Context, Provider) error { calls++; return nil })
			if tc.allowed {
				if calls != 1 || got.Selected == nil || got.Fallback != "" {
					t.Fatalf("expected one invocation, got %d, %+v", calls, got)
				}
			} else if calls != 0 || got.Selected != nil || got.Fallback != ManualTranslation || got.Attempts[len(got.Attempts)-1].Reason != "observation outside live window" {
				t.Fatalf("expected refusal, got %d calls, %+v", calls, got)
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"translation.example.org/mcp", "translation.example.org.invalid/mcp"},
		{"https://", "http://"},
		{"demo", "../demo"},
		{"live", "recently_observed"},
		{"authRequired\":false", "authRequired\":true"},
		{"hostMatches\":true", "hostMatches\":false"},
		{"\"id\":\"ep_demo\"", "\"id\":\"ep_different\""},
		{"0123456789abcdef", "invalid"},
		{"\"type\":\"string\"", "\"type\":\"number\""},
		{"\"type\":\"string\"", "\"type\":\"string\",\"enum\":[\"invalid\"]"},
		{"\"required\":[\"text\"", "\"required\":[\"key\",\"text\""},
		{"\"name\":\"translate\"", "\"name\":\"unknown\""},
		{"\"name\":\"translate\"", "\"annotations\":{\"destructiveHint\":true},\"name\":\"translate\""},
	} {
		t.Run(tc.to, func(t *testing.T) {
			r := fixture(t, Translate, tc.from, tc.to)
			got := r.Use(t.Context(), Translate, func(context.Context, Provider) error { t.Fatal("invoked"); return nil })
			if got.Selected != nil || got.Fallback != ManualTranslation || len(got.Attempts) == 0 {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestFailureNoRetry(t *testing.T) {
	r := fixture(t, Retrieve, "", "")
	calls := 0
	result := r.Use(t.Context(), Retrieve, func(context.Context, Provider) error { calls++; return errors.New("sensitive request details") })
	if calls != 1 || result.Fallback != DirectRetrieval || result.Attempts[len(result.Attempts)-1].Reason != "tool call failed" {
		t.Fatal(result)
	}
}

func TestBoundedSearch(t *testing.T) {
	for _, scenario := range []string{"timeout", "size", "redirect", "malformed"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			r := Resolver{Transport: transport(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("followed redirect or retried")
				}
				switch scenario {
				case "timeout":
					<-req.Context().Done()
					return nil, req.Context().Err()
				case "size":
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}" + strings.Repeat(" ", maxBytes)))}, nil
				case "redirect":
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://untrusted.invalid/"}}, Body: http.NoBody}, nil
				default:
					return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
				}
			})}
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			got := r.Resolve(ctx, Retrieve)
			if len(got.Attempts) != 1 || got.Fallback != DirectRetrieval || got.Selected != nil || (scenario == "timeout" && got.Attempts[0].Reason != "registry timeout") {
				t.Fatal(got)
			}
		})
	}
}

func TestLiveDiscovery(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_DISCOVERY") != "1" {
		t.Skip("set RIPPLE_LIVE_DISCOVERY=1 for anonymous Wellknown searches")
	}
	for _, cap := range []Capability{Translate, Retrieve} {
		result := (Resolver{}).Resolve(t.Context(), cap)
		t.Logf("%s: %+v", cap, result)
		if len(result.Attempts) == 0 || result.Attempts[0].Handle == "" || result.Selected != nil {
			t.Errorf("%s: expected search evidence with no approved endpoints", cap)
		}
	}
}
