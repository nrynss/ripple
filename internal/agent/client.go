// Package agent generates review drafts from public monitor records. Its
// OpenCode Go provider retains submitted content. Do not add case inputs.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nrynss/ripple/internal/documents"
)

// OpenCode Go, https://opencode.ai/docs/console/harnesses
const (
	Model    = "subq-savant-1.4-free"
	endpoint = "https://opencode.ai/inference/go/openai/v1/responses"
	maxReply = 16 << 20
	// Output tokens include reasoning. Keep this within the model's 4M limit.
	maxOutput = 1 << 20
	// Replies are not streamed, so this bounds the whole generation.
	replyTimeout = 10 * time.Minute
)

// Client defaults to offline replay only. Set LiveUseVerified only after the
// readiness checks in docs/readiness.md pass. The free model does not train on
// requests, but the provider retains them and may review them for misuse.
type Client struct {
	Instructions    Instructions
	LiveUseVerified bool
	APIKey          string
	Transport       http.RoundTripper
	Archive         documents.Archive
}

type request struct {
	Model           string `json:"model"`
	Instructions    string `json:"instructions"`
	Input           string `json:"input"`
	Store           bool   `json:"store"`
	MaxOutputTokens int    `json:"max_output_tokens"`
}

type response struct {
	Status string          `json:"status"`
	Error  json.RawMessage `json:"error"`
	Output []struct {
		Type    string
		Role    string
		Content []struct{ Type, Text string }
	}
}

var malformed = errors.New("malformed provider response")

// ask uses independent, non-streaming Responses calls. Never expose raw HTTP
// errors, provider replies or refusals in a review record.
func (c Client) ask(ctx context.Context, session, instructions string, input any) (string, error) {
	if _, offline := c.Transport.(replay); !offline && !c.LiveUseVerified {
		return "", errors.New("OpenCode Go policy extraction use unverified")
	}
	if strings.TrimSpace(c.APIKey) == "" {
		return "", errors.New("OpenCode Go key unavailable")
	}
	data, err := json.Marshal(input)
	if err != nil {
		return "", errors.New("invalid public input")
	}
	body, err := json.Marshal(request{Model, instructions, string(data), false, maxOutput})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Ripple-Policy-Extractor/1.0")
	req.Header.Set("x-opencode-session", session)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	client := http.Client{Transport: c.Transport, Timeout: replyTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("OpenCode Go request failed")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return "", errors.New("OpenCode Go quota unavailable")
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", errors.New("OpenCode Go access denied")
	case http.StatusOK:
	default:
		return "", errors.New("unexpected OpenCode Go status")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxReply+1))
	var r response
	if err != nil || len(raw) > maxReply || !utf8.Valid(raw) || json.Unmarshal(raw, &r) != nil {
		return "", malformed
	}
	if r.Status != "completed" || r.Error != nil && string(r.Error) != "null" {
		return "", errors.New("provider did not complete request")
	}
	var text string
	for _, out := range r.Output {
		if out.Type == "reasoning" {
			continue
		}
		if out.Type != "message" || out.Role != "assistant" || len(out.Content) == 0 {
			return "", malformed
		}
		for _, part := range out.Content {
			if part.Type == "refusal" {
				return "", errors.New("provider refused request")
			}
			if part.Type != "output_text" || text != "" || strings.TrimSpace(part.Text) == "" {
				return "", malformed
			}
			text = strings.TrimSpace(part.Text)
		}
	}
	if text == "" {
		return "", malformed
	}
	return text, nil
}
