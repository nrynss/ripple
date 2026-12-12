package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type replay string

// Replay simulates the three model replies for the archived senior expansion
// only. Set APIKey to "replay". This transport never calls a network.
func Replay(candidate []byte) http.RoundTripper { return replay(candidate) }

func (p replay) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var q request
	var in publicInput
	if req.Header.Get("Authorization") != "Bearer replay" || req.URL.String() != endpoint || json.NewDecoder(req.Body).Decode(&q) != nil || q.Model != Model || json.Unmarshal([]byte(q.Input), &in) != nil || in.DemonstrationDate != "2024-10-29" {
		return nil, errors.New("not a senior expansion replay")
	}
	var text string
	switch q.Instructions {
	case classify:
		text = "RELEVANT"
	case generate:
		text = string(p)
	case review:
		text = "VERIFIED"
	default:
		return nil, errors.New("unexpected replay stage")
	}
	raw, err := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw))}, nil
}
