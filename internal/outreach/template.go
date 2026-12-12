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

const English = "Case {{case_id}}. AB PM-JAY coverage has expanded to people aged 70 and over. Please contact your caseworker to check whether the change applies to you."
const Malayalam = "കേസ് {{case_id}}. എബി പിഎം-ജെഎവൈ ആരോഗ്യ പരിരക്ഷ 70 വയസ്സ് തികഞ്ഞ എല്ലാവർക്കും ലഭ്യമാക്കിയിട്ടുണ്ട്. ഈ മാറ്റം നിങ്ങൾക്ക് ബാധകമാണോ എന്ന് അറിയാൻ നിങ്ങളുടെ കേസ് വർക്കറെ ബന്ധപ്പെടുക."

var slot = regexp.MustCompile(`\{\{[a-z_]+\}\}`)

func placeholders(text string) (map[string]int, bool) {
	counts := map[string]int{}
	remainder := slot.ReplaceAllStringFunc(text, func(key string) string { counts[key]++; return "" })
	return counts, !strings.ContainsAny(remainder, "{}")
}

func valid(text string) bool {
	if len(text) > 4096 || !utf8.ValidString(text) || strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Malayalam, r) }) < 0 {
		return false
	}
	want, _ := placeholders(English)
	got, ok := placeholders(text)
	return ok && maps.Equal(want, got)
}

type Translator struct {
	Resolver discovery.Resolver
	Call     func(context.Context, discovery.Provider, string, string) (string, error)
}

// Translate has no case argument or request headers. Fill placeholders only
// after the anonymous adapter has returned a validated public template.
func (t Translator) Translate(ctx context.Context) (string, string) {
	var text string
	result := t.Resolver.Use(ctx, discovery.Translate, func(ctx context.Context, p discovery.Provider) error {
		if t.Call == nil {
			return errors.New("translator unavailable")
		}
		var err error
		text, err = t.Call(ctx, p, English, "ml")
		if err != nil || !valid(text) {
			return errors.New("manual translation required")
		}
		return nil
	})
	if result.Selected == nil || result.Fallback != "" {
		return "", discovery.ManualTranslation
	}
	return text, result.Selected.Handle + "/" + result.Selected.Tool
}
