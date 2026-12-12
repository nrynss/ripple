package outreach

import (
	"context"
	"github.com/nrynss/ripple/internal/discovery"
	"testing"
)

func TestTranslationBoundary(t *testing.T) {
	for _, bad := range []string{"കേസ്", "കേസ് {{name}}", "കേസ് {{case_id}}{{case_id}}", "കേസ് {{case_id}} {unknown}", "Case {{case_id}}"} {
		tr := Replay()
		called := 0
		tr.Call = func(ctx context.Context, p discovery.Provider, text, lang string) (string, error) {
			called++
			if text != English || lang != "ml" || p.Tool != "translate" {
				t.Fatal("unexpected translator input")
			}
			return bad, nil
		}
		if text, source := tr.Translate(t.Context()); text != "" || source != discovery.ManualTranslation || called != 1 {
			t.Fatal("unsafe translation accepted", bad)
		}
	}
	tr := Replay()
	tr.Resolver.Trusted = nil
	tr.Call = func(context.Context, discovery.Provider, string, string) (string, error) {
		t.Fatal("untrusted tool called")
		return "", nil
	}
	if _, source := tr.Translate(t.Context()); source != discovery.ManualTranslation {
		t.Fatal("fallback missing")
	}
}
