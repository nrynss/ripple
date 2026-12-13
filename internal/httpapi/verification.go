package httpapi

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nrynss/ripple/internal/discovery"
)

// Only a reviewer's explicit request can cross-check an archived release.
// Verification shares a single allowance across the workspace, independent
// of scheduled inbox reads. It never replaces the official text.
type verification struct {
	check func(context.Context, string, string) discovery.Result
	mu    sync.Mutex
	next  time.Time
}

type verificationView struct {
	ID           string `json:"id"`
	SHA256       string `json:"sha256"`
	Provider     string `json:"provider,omitempty"`
	MatchedWords int    `json:"matched_words,omitempty"`
	Fallback     string `json:"fallback,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

func (a *API) verifyRelease(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	v := &a.verification
	if a.mode != ModeLive {
		http.NotFound(w, r)
		return
	}
	// The scheme guard above consumes ?scheme=; no other query is accepted.
	query := r.URL.Query()
	query.Del("scheme")
	if r.ContentLength != 0 || len(query) != 0 {
		http.Error(w, "only an archived release can be checked", 400)
		return
	}
	if !v.mu.TryLock() {
		http.Error(w, "verification in progress", 429)
		return
	}
	defer v.mu.Unlock()
	if wait := time.Until(v.next); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		http.Error(w, "verification requested recently", 429)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	watchCtx := ctx
	if w := st.watch.Load(); w != nil && w.ctx != nil {
		watchCtx = w.ctx
	}
	stop := context.AfterFunc(watchCtx, cancel)
	defer stop()
	d, err := st.monitor.Find(ctx, r.PathValue("digest"))
	if err != nil || d.ID != r.PathValue("id") {
		http.Error(w, "pending release not found", 404)
		return
	}
	text, err := st.monitor.VerifiedPassage(d, st.archive)
	if err != nil {
		http.Error(w, "official archive could not be verified", 409)
		return
	}
	v.next = time.Now().Add(time.Minute)
	result := v.check(ctx, d.URL, text)
	view := verificationView{ID: d.ID, SHA256: d.SHA256}
	if result.Selected != nil {
		view.Provider = result.Selected.Handle
	}
	if result.Fallback == "" && result.Selected != nil && result.MatchedWords > 0 {
		view.MatchedWords = result.MatchedWords
	} else {
		view.Fallback = discovery.DirectRetrieval
		// Only local refusal reasons are returned. A later unapproved
		// search hit must not hide why a pinned candidate was refused.
		attempts := result.Attempts
		if result.Selected != nil && len(attempts) > 0 {
			attempts = attempts[len(attempts)-1:]
		}
		var reasons []string
		for _, a := range attempts {
			if !slices.Contains(reasons, a.Reason) {
				reasons = append(reasons, a.Reason)
			}
		}
		view.Reason = strings.Join(reasons, ", ")
	}
	respond(w, 200, view)
}
