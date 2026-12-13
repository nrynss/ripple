package outreach

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/nrynss/ripple/internal/discovery"
)

func templates(t *testing.T) Templates {
	t.Helper()
	text := map[string]string{}
	for _, language := range []string{"en", "ml"} {
		b, err := os.ReadFile("../../schemes/pmjay/outreach." + language + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		text[language] = strings.TrimSpace(string(b))
	}
	return Templates{Language: "ml", Text: text}
}

func TestTemplateCheck(t *testing.T) {
	good := templates(t)
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]Templates{
		"no English":          {Language: "ml", Text: map[string]string{"ml": good.Text["ml"]}},
		"unknown language":    {Language: "xx", Text: good.Text},
		"wrong script":        {Language: "ml", Text: map[string]string{"en": good.Text["en"], "ml": good.Text["en"]}},
		"missing placeholder": {Language: "ml", Text: map[string]string{"en": good.Text["en"], "ml": "കേസ്"}},
	} {
		if bad.Check() == nil {
			t.Error("accepted", name)
		}
	}
}

// An English scheme needs no translator, so none is called.
func TestEnglishNeedsNoTranslator(t *testing.T) {
	tr := Replay(templates(t))
	tr.Templates.Language = "en"
	tr.Call = func(context.Context, discovery.Provider, string, string) (string, error) {
		t.Fatal("translator called")
		return "", nil
	}
	if text, source := tr.Translate(t.Context()); text != tr.Templates.Text["en"] || source != "reviewed template" {
		t.Fatal(text, source)
	}
}

func TestTranslationBoundary(t *testing.T) {
	for _, bad := range []string{"കേസ്", "കേസ് {{name}}", "കേസ് {{case_id}}{{case_id}}", "കേസ് {{case_id}} {unknown}", "Case {{case_id}}"} {
		tr := Replay(templates(t))
		called := 0
		tr.Call = func(ctx context.Context, p discovery.Provider, text, lang string) (string, error) {
			called++
			if text != tr.Templates.Text["en"] || lang != "ml" || p.Tool != "translate" {
				t.Fatal("unexpected translator input")
			}
			return bad, nil
		}
		if text, source := tr.Translate(t.Context()); text != "" || source != discovery.ManualTranslation || called != 1 {
			t.Fatal("unsafe translation accepted", bad)
		}
	}
	tr := Replay(templates(t))
	tr.Resolver.Trusted = nil
	tr.Call = func(context.Context, discovery.Provider, string, string) (string, error) {
		t.Fatal("untrusted tool called")
		return "", nil
	}
	if _, source := tr.Translate(t.Context()); source != discovery.ManualTranslation {
		t.Fatal("fallback missing")
	}
}
