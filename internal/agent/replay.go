package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type replay struct {
	Instructions
	candidate []byte
}

// Replay simulates the three model replies for a scheme's recorded release
// only. Set APIKey to "replay". This transport never calls a network.
func Replay(i Instructions, candidate []byte) http.RoundTripper { return replay{i, candidate} }

func (p replay) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var q request
	var in publicInput
	if req.Header.Get("Authorization") != "Bearer replay" || req.URL.String() != endpoint || json.NewDecoder(req.Body).Decode(&q) != nil || q.Model != Model || json.Unmarshal([]byte(q.Input), &in) != nil || in.DemonstrationDate == "" || in.DemonstrationDate != p.Recorded[in.Source].Date {
		return nil, errors.New("not the recorded release")
	}
	var text string
	switch q.Instructions {
	case p.classify():
		text = "RELEVANT"
	case p.generate():
		text = string(p.candidate)
	case p.review():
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
