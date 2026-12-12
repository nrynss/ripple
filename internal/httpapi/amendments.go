package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// Extraction is one reviewer's request to draft an amendment from an official
// release. It never holds a prompt, a model reply or a provider's error.
type Extraction struct {
	ID            string `json:"id"`
	Release       string `json:"release_id"`
	EffectiveFrom string `json:"effective_from,omitempty"`
	Reviewer      string `json:"reviewer"`
	Status        string `json:"status"`
	Stage         string `json:"stage"`
	Reason        string `json:"reason,omitempty"`
	Source        string `json:"source_sha256,omitempty"`
	StartedAt     string `json:"started_at"`
	FinishedAt    string `json:"finished_at,omitempty"`
}

const (
	running     = "running"
	proposing   = "proposing"
	interrupted = "interrupted"
	notProposed = "the draft could not be added to the policy history, perhaps because this release and date already have one"
	// Extraction makes at most four model calls of up to ten minutes each.
	extractionTimeout = 45 * time.Minute
)

var releaseID = regexp.MustCompile(`^[0-9]{1,12}$`)

// openExtraction restores the reviewed amendment, if there is one. It never
// repeats a model call: work that a restart cut short stays interrupted.
func (a *API) openExtraction(ctx context.Context) error {
	w := a.db.Writer()
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS extractions (
 id TEXT PRIMARY KEY NOT NULL, reviewer TEXT NOT NULL, request_key TEXT NOT NULL,
 release_id TEXT NOT NULL, effective_from TEXT NOT NULL,
 status TEXT NOT NULL, stage TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
 source_sha256 TEXT NOT NULL DEFAULT '', candidate_json TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '',
 UNIQUE(reviewer,request_key))`); err != nil {
		return err
	}
	if _, err := w.ExecContext(ctx, `UPDATE extractions SET status=?,reason='the service stopped before this finished',finished_at=? WHERE status=?`, interrupted, now(), running); err != nil {
		return err
	}
	// A draft that cannot be added leaves the one before it in place.
	for {
		var id, status string
		err := a.db.Reader().QueryRowContext(ctx, `SELECT id,status FROM extractions WHERE status IN (?,?) ORDER BY rowid DESC LIMIT 1`, proposing, agent.Reviewed).Scan(&id, &status)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err == nil {
			err = a.adopt(ctx, id)
		}
		if err == nil {
			break
		}
		if status != proposing {
			return err
		}
		if err := a.finish(ctx, id, agent.NeedsReview, "proposal", notProposed); err != nil {
			return err
		}
	}
	ctx, a.stopExtraction = context.WithCancel(ctx)
	a.extraction = ctx
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (a *API) finish(ctx context.Context, id, status, stage, reason string) error {
	_, err := a.db.Writer().ExecContext(ctx, `UPDATE extractions SET status=?,stage=?,reason=?,finished_at=? WHERE id=?`, status, stage, reason, now(), id)
	return err
}

// decided reports whether a person has approved any amendment. From then on
// this workspace keeps it.
func (a *API) decided(ctx context.Context, except string) (bool, error) {
	var found bool
	err := a.db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approvals WHERE id<>?)`, except).Scan(&found)
	return found, err
}

// adopt turns a saved draft into the workspace's amendment, replacing one that
// nobody has approved. Repeating it after a crash returns the same commit.
func (a *API) adopt(ctx context.Context, id string) error {
	a.mu.Lock() // an approval must not land while its amendment is replaced
	defer a.mu.Unlock()
	var source, raw string
	if err := a.db.Reader().QueryRowContext(ctx, `SELECT source_sha256,candidate_json FROM extractions WHERE id=?`, id).Scan(&source, &raw); err != nil {
		return err
	}
	p, err := policy.Parse([]byte(raw))
	if err != nil {
		return err
	}
	c, err := a.propose(ctx, source, p)
	if err != nil {
		return err
	}
	if other, err := a.decided(ctx, c.CandidateCommit); err != nil || other {
		return errors.Join(err, errors.New("another amendment is already approved"))
	}
	if err := a.openApproval(ctx, c, func(ctx context.Context, e policy.Evidence) error {
		if e != p.Evidence["expansion"] || e.SourceSHA256 != source {
			return history.ErrPreview
		}
		d, err := a.monitor.Find(ctx, source)
		if err != nil || d.URL != e.Location {
			return history.ErrPreview
		}
		text, err := d.VerifiedPassage(a.archive)
		if err != nil || !strings.Contains(text, e.Passage) {
			return history.ErrPreview
		}
		return nil
	}); err != nil {
		return err
	}
	return a.finish(ctx, id, agent.Reviewed, "proposal", "")
}

func (a *API) extractions(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	list := []Extraction{}
	if a.mode == ModeLive {
		rows, err := a.db.Reader().QueryContext(r.Context(), `SELECT id,release_id,effective_from,reviewer,status,stage,reason,source_sha256,started_at,finished_at FROM extractions ORDER BY rowid DESC LIMIT 10`)
		if err != nil {
			http.Error(w, "extractions unavailable", 503)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var e Extraction
			if err := rows.Scan(&e.ID, &e.Release, &e.EffectiveFrom, &e.Reviewer, &e.Status, &e.Stage, &e.Reason, &e.Source, &e.StartedAt, &e.FinishedAt); err != nil {
				http.Error(w, "extractions unavailable", 503)
				return
			}
			list = append(list, e)
		}
		if rows.Err() != nil {
			http.Error(w, "extractions unavailable", 503)
			return
		}
	}
	respond(w, 200, list)
}

func (a *API) extract(w http.ResponseWriter, r *http.Request, u Reviewer) {
	var req struct {
		Release       string `json:"release_id"`
		EffectiveFrom string `json:"effective_from"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	valid := d.Decode(&req) == nil && d.Decode(new(any)) == io.EOF && releaseID.MatchString(req.Release)
	if valid && req.EffectiveFrom != "" {
		_, err := time.Parse(time.DateOnly, req.EffectiveFrom)
		valid = err == nil
	}
	if !valid {
		http.Error(w, "enter a release number and a date as YYYY-MM-DD", 400)
		return
	}
	if reason := a.late(req.EffectiveFrom); reason != "" {
		http.Error(w, reason, 400)
		return
	}
	if a.mode != ModeLive {
		http.Error(w, "replay uses one recorded amendment", 409)
		return
	}
	if a.extractor.APIKey == "" {
		http.Error(w, "extraction unavailable: OPENCODE_API_KEY is not configured", 503)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// A repeated request reports the first one instead of calling the model again.
	key, id := r.Header.Get("Idempotency-Key"), ""
	err := a.db.Reader().QueryRowContext(r.Context(), `SELECT id FROM extractions WHERE reviewer=? AND request_key=?`, u.ID, key).Scan(&id)
	if err == nil {
		respond(w, 202, map[string]string{"id": id})
		return
	}
	var busy, decided bool
	if errors.Is(err, sql.ErrNoRows) {
		err = a.db.Reader().QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM extractions WHERE status IN (?,?))`, running, proposing).Scan(&busy)
	}
	if err == nil {
		decided, err = a.decided(r.Context(), "")
	}
	switch {
	case err != nil || a.closed:
		http.Error(w, "extraction unavailable", 503)
		return
	case busy:
		http.Error(w, "another release is being read", 409)
		return
	case decided:
		http.Error(w, "this workspace already has an approved amendment", 409)
		return
	}
	id = rand.Text()
	if _, err := a.db.Writer().ExecContext(r.Context(), `INSERT INTO extractions(id,reviewer,request_key,release_id,effective_from,status,stage,started_at) VALUES(?,?,?,?,?,?,'source',?)`,
		id, u.ID, key, req.Release, req.EffectiveFrom, running, now()); err != nil {
		http.Error(w, "extraction unavailable", 503)
		return
	}
	a.records.active.Add(1)
	go func() {
		defer a.records.active.Done()
		a.runExtraction(id, req.Release, req.EffectiveFrom)
	}()
	respond(w, 202, map[string]string{"id": id})
}

// late explains why a rule that starts after the synthetic cases' fixed date
// can never pass a preview.
func (a *API) late(effectiveFrom string) string {
	if date, err := a.suiteDate(); err != nil || effectiveFrom > date {
		return "the synthetic cases are dated " + date + ", so a rule that starts later cannot be previewed"
	}
	return ""
}

func (a *API) runExtraction(id, release, effectiveFrom string) {
	ctx, cancel := context.WithTimeout(a.extraction, extractionTimeout)
	defer cancel()
	// Record the outcome even while shutting down. Close waits for this.
	save, stop := context.WithTimeout(context.WithoutCancel(a.extraction), extractionTimeout+time.Minute)
	defer stop()
	r := a.readRelease(ctx, save, id, release, effectiveFrom)
	if a.extraction.Err() != nil && r.Status != agent.Reviewed {
		r.Status, r.Reason = interrupted, "the service stopped before this finished"
	}
	if r.Status == agent.Reviewed {
		if a.adopt(save, id) == nil {
			return
		}
		r = agent.Result{Status: agent.NeedsReview, Stage: "proposal", Reason: notProposed}
	}
	_ = a.finish(save, id, r.Status, r.Stage, r.Reason)
}

// readRelease saves a reviewed draft before anything depends on it, so a crash
// afterwards resumes from the saved draft and not from the model.
func (a *API) readRelease(ctx, save context.Context, id, release, effectiveFrom string) agent.Result {
	fail := func(stage, reason string) agent.Result {
		return agent.Result{Status: agent.NeedsReview, Stage: stage, Reason: reason}
	}
	d, err := a.monitor.Release(ctx, release)
	if err != nil || d.Status != monitor.Pending {
		return fail("source", "the official release could not be read")
	}
	if _, err := a.db.Writer().ExecContext(save, `UPDATE extractions SET stage='extraction',source_sha256=? WHERE id=?`, d.SHA256, id); err != nil {
		return fail("source", "the source could not be recorded")
	}
	r := a.extractor.Extract(ctx, a.monitor, d.SHA256, effectiveFrom)
	if r.Status != agent.Reviewed {
		return r
	}
	if reason := a.late(r.Candidate.EffectiveFrom); reason != "" {
		return fail("proposal", reason)
	}
	raw, err := json.Marshal(r.Candidate)
	if err == nil {
		_, err = a.db.Writer().ExecContext(save, `UPDATE extractions SET status=?,stage='proposal',candidate_json=? WHERE id=?`, proposing, string(raw), id)
	}
	if err != nil {
		return fail("proposal", "the draft could not be saved")
	}
	return r
}
