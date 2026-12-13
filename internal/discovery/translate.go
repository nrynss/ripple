package discovery

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

var faceabot = Provider{Translate, "faceabot-translate", "https://faceabot.com/tools-mcp/translate", "translate_text"}

// TranslationResolver approves only the anonymous English to Malayalam adapter.
func TranslationResolver(transport http.RoundTripper) Resolver {
	return Resolver{Trusted: []Provider{faceabot}, Transport: transport}
}

// TranslateTemplate must run inside Use. Its caller supplies the public
// English template, checks script and slots, and fills private values locally.
func (r Resolver) TranslateTemplate(ctx context.Context, p Provider, english, language string) (string, error) {
	unavailable := errors.New("manual translation required")
	selected, ok := ctx.Value(selectionKey{}).(Selection)
	if !ok || selected.Provider != p || p != faceabot || language != "ml" ||
		len(english) > 4096 || !utf8.ValidString(english) || strings.TrimSpace(english) == "" {
		return "", unavailable
	}
	var reply struct {
		IsError           bool
		StructuredContent struct {
			Translation string
			Source      string `json:"source_lang"`
			Target      string `json:"target_lang"`
		}
	}
	args := map[string]any{"text": english, "source_lang": "en", "target_lang": language}
	reason := r.call(ctx, selected, args, &reply)
	out := reply.StructuredContent
	if reason != "" || reply.IsError || out.Source != "en" || out.Target != language || len(out.Translation) > 4096 || strings.TrimSpace(out.Translation) == "" {
		return "", unavailable
	}
	return out.Translation, nil
}
