package httpapi

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	replaced    = "replaced"
	// Extraction makes at most four model calls of up to ten minutes each.
	extractionTimeout = 45 * time.Minute
)

var errDecided = errors.New("another amendment is already approved")

func proposalFailure(err error) string {
	if errors.Is(err, errDecided) {
		return "another amendment was approved first"
	}
	return "the draft could not be added to the policy history"
}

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
		if err = a.finish(ctx, id, agent.NeedsReview, "proposal", proposalFailure(err)); err != nil {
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
	var source, raw, date, reviewer string
	if err := a.db.Reader().QueryRowContext(ctx, `SELECT source_sha256,candidate_json,effective_from,reviewer FROM extractions WHERE id=?`, id).Scan(&source, &raw, &date, &reviewer); err != nil {
		return err
	}
	p, err := policy.Parse([]byte(raw))
	if err != nil {
		return err
	}
	c, err := a.propose(ctx, source, p)
	if err != nil {
		// Approval moves the base, so nothing new can be proposed after it.
		if decided, _ := a.decided(ctx, ""); decided {
			return errors.Join(errDecided, err)
		}
		return err
	}
	if other, err := a.decided(ctx, c.CandidateCommit); err != nil || other {
		return cmp.Or(err, errDecided)
	}
	if date == "" {
		reviewer = "" // the release itself gives the date
	}
	if err := a.openApproval(ctx, c, reviewer, func(ctx context.Context, e policy.Evidence) error {
		if e != p.Evidence["expansion"] || e.SourceSHA256 != source {
			return history.ErrPreview
		}
		d, err := a.monitor.Find(ctx, source)
		if err != nil || d.URL != e.Location {
			return history.ErrPreview
		}
		text, err := a.monitor.VerifiedPassage(d, a.archive)
		if err != nil || !strings.Contains(text, e.Passage) {
			return history.ErrPreview
		}
		return nil
	}); err != nil {
		return err
	}
	if err := a.finish(ctx, id, agent.Reviewed, "proposal", ""); err != nil {
		return err
	}
	_, err = a.db.Writer().ExecContext(ctx, `UPDATE extractions SET status=? WHERE status=? AND id<>?`, replaced, agent.Reviewed, id)
	return err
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
	valid := d.Decode(&req) == nil && d.Decode(new(any)) == io.EOF
	if valid {
		// The scheme's source owns the ID shape and canonical URL: PIB
		// accepts a 1-12 digit PRID exactly as before, Irish a slug.
		if source := a.scheme.Source(); source != nil {
			_, err := source.DocumentURL(req.Release)
			valid = err == nil
		} else {
			valid = false
		}
	}
	if valid && req.EffectiveFrom != "" {
		_, err := time.Parse(time.DateOnly, req.EffectiveFrom)
		valid = err == nil
	}
	if !valid {
		http.Error(w, "enter a release number and a date as YYYY-MM-DD", 400)
		return
	}
	if req.EffectiveFrom != "" {
		if reason := a.unusable(req.EffectiveFrom); reason != "" {
			http.Error(w, reason, 400)
			return
		}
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

// unusable explains why a rule with this start date can never pass a preview:
// it must not predate the rule it amends or follow the cases' fixed date.
func (a *API) unusable(effectiveFrom string) string {
	first, last := a.scheme.Baseline.EffectiveFrom, a.scheme.EvaluationDate
	if effectiveFrom < first || effectiveFrom > last {
		return "the effective date must be from " + first + " to " + last + ", when the earlier rule and the synthetic cases apply"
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
		err := a.adopt(save, id)
		if err == nil {
			return
		}
		r = agent.Result{Status: agent.NeedsReview, Stage: "proposal", Reason: proposalFailure(err)}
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
	if _, limited := errors.AsType[monitor.Limited](err); limited {
		return fail("source", "the official site asked for fewer requests, so try again in 10 minutes or more")
	}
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
	if reason := a.unusable(r.Candidate.EffectiveFrom); reason != "" {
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
