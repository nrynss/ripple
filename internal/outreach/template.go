// Package outreach prepares drafts for human review. It has no delivery path.
package outreach

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nrynss/ripple/internal/discovery"
)

// Templates are one scheme's public wording. English is always present and is
// the source that a translator receives. Reviewed translations are optional.
type Templates struct {
	Language string // the language of drafts
	Text     map[string]string
}

// Only these scripts can be checked, so only these languages can be drafted.
var scripts = map[string]*unicode.RangeTable{"en": unicode.Latin, "ml": unicode.Malayalam}

// Check refuses a scheme whose own templates could not be used for a draft.
func (t Templates) Check() error {
	if scripts[t.Language] == nil || len(t.Text) == 0 || t.Text["en"] == "" {
		return errors.New("outreach: unsupported language or missing English template")
	}
	for language, text := range t.Text {
		if scripts[language] == nil || !t.valid(language, text) {
			return errors.New("outreach: invalid template for " + language)
		}
	}
	return nil
}

var slot = regexp.MustCompile(`\{\{[a-z_]+\}\}`)

func placeholders(text string) (map[string]int, bool) {
	counts := map[string]int{}
	remainder := slot.ReplaceAllStringFunc(text, func(key string) string { counts[key]++; return "" })
	return counts, !strings.ContainsAny(remainder, "{}")
}

func (t Templates) valid(language, text string) bool {
	if len(text) > 4096 || !utf8.ValidString(text) || strings.IndexFunc(text, func(r rune) bool { return unicode.Is(scripts[language], r) }) < 0 {
		return false
	}
	want, _ := placeholders(t.Text["en"])
	got, ok := placeholders(text)
	return ok && maps.Equal(want, got)
}

type Translator struct {
	Templates Templates
	Resolver  discovery.Resolver
	Call      func(context.Context, discovery.Provider, string, string) (string, error)
}

// Translate has no case argument or request headers. Fill placeholders only
// after the anonymous adapter has returned a validated public template.
func (t Translator) Translate(ctx context.Context) (string, string) {
	if t.Templates.Language == "en" {
		return t.Templates.Text["en"], "reviewed template"
	}
	var text string
	result := t.Resolver.Use(ctx, discovery.Translate, func(ctx context.Context, p discovery.Provider) error {
		if t.Call == nil {
			return errors.New("translator unavailable")
		}
		var err error
		text, err = t.Call(ctx, p, t.Templates.Text["en"], t.Templates.Language)
		if err != nil || !t.Templates.valid(t.Templates.Language, text) {
			return errors.New("manual translation required")
		}
		return nil
	})
	if result.Selected == nil || result.Fallback != "" {
		return "", discovery.ManualTranslation
	}
	return text, result.Selected.Handle + "/" + result.Selected.Tool
}
