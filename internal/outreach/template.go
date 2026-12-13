// Package outreach prepares drafts for human review. It has no delivery path.
package outreach

import (
	"context"
	"errors"
	"net/http"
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
		if !validTemplate(language, text) {
			return errors.New("outreach: invalid template for " + language)
		}
	}
	return nil
}

// Only the case identifier has a local substitution. The source and the
// translation must each contain that one slot exactly once.
const caseSlot = "{{case_id}}"

func validTemplate(language, text string) bool {
	script := scripts[language]
	if script == nil || len(text) > 4096 || !utf8.ValidString(text) {
		return false
	}
	before, after, found := strings.Cut(text, caseSlot)
	if !found || strings.ContainsAny(before+after, "{}") {
		return false
	}
	// A slot name or a digit alone cannot establish the target language.
	letter := false
	for _, r := range before + after {
		if unicode.Is(unicode.Bidi_Control, r) || (unicode.IsControl(r) && r != '\n' && r != '\t') {
			return false
		}
		if unicode.IsLetter(r) && unicode.Is(script, r) {
			letter = true
		}
	}
	return letter
}

type Translator struct {
	Templates Templates
	Resolver  discovery.Resolver
	Call      func(context.Context, discovery.Provider, string, string) (string, error)
}

// Live uses the anonymous, pinned tool only when a draft needs translation.
// Creating the workspace and reopening a draft make no provider requests.
func Live(t Templates, transport http.RoundTripper) Translator {
	r := discovery.TranslationResolver(transport)
	return Translator{Templates: t, Resolver: r, Call: r.TranslateTemplate}
}

// Translate has no case argument or request headers. Fill placeholders only
// after the anonymous adapter has returned a validated public template.
func (t Translator) Translate(ctx context.Context) (string, string) {
	if t.Templates.Check() != nil {
		return "", discovery.ManualTranslation
	}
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
		if err != nil || !validTemplate(t.Templates.Language, text) {
			return errors.New("manual translation required")
		}
		return nil
	})
	if result.Selected == nil || result.Fallback != "" {
		return "", discovery.ManualTranslation
	}
	return text, result.Selected.Handle + "/" + result.Selected.Tool
}
