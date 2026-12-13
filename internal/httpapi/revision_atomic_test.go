package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/history"
)

// armedTransport wraps a revisable fixture: it counts PIB requests and,
// while armed, signals once a fetched release page is on its way back
// to the monitor. Fetching is the step immediately before the monitor
// records that page, so the signal means "record is next" — whichever
// listed release the refresh reaches first (the fixture page for the
// unrelated release may be fetched and parked first; the drafted
// release's pending row still cannot change while frozen).
type armedTransport struct {
	inner   *revisable
	armed   atomic.Bool
	pib     atomic.Int32
	fetched chan struct{}
	once    sync.Once
}

func (w *armedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := w.inner.RoundTrip(r)
	if r.URL.Host == "www.pib.gov.in" {
		w.pib.Add(1)
		if w.armed.Load() && r.URL.Path == "/PressReleasePage.aspx" {
			w.once.Do(func() { close(w.fetched) })
		}
	}
	return resp, err
}

func openAtomicApproval(t *testing.T, dir string, w *armedTransport) (*API, *httptest.Server) {
	t.Helper()
	a, err := openMode(t, dir, ModeLive, Live{OpenCodeAPIKey: providerCanary, Transport: w,
		Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: &cloud{}}}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	t.Cleanup(s.Close)
	return a, s
}

func countRows(t *testing.T, a *API, query string, arg any) int {
	t.Helper()
	var n int
	if err := a.db.Reader().QueryRowContext(t.Context(), query, arg).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Revision recorded first: the approval attempt is refused and leaves
// nothing behind — no approval row, no activation intent, no merge —
// with the draft still pending and its cited archive bytes untouched.
func TestRevisionRecordedFirstLeavesNoApprovalIntent(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	a, s := openAtomicApproval(t, t.TempDir(), &armedTransport{inner: o, fetched: make(chan struct{})})
	e := draftRevisable(t, s, "one")
	before := reviewOf(t, s, "/api/review")
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)

	activator := a.active().amendment.Load().activator
	activeBefore, errBefore := activator.Active(t.Context(), before.Candidate.Scheme)
	if !errors.Is(errBefore, sql.ErrNoRows) {
		t.Fatalf("active before approval: %q %v", activeBefore, errBefore)
	}
	candidateBefore, err := a.history.Candidate(t.Context(), before.Candidate.Branch)
	if err != nil {
		t.Fatal(err)
	}

	o.setText(revisedQuote)
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)
	if state := reviewOf(t, s, "/api/review"); state.Revision == nil || !state.Revision.Revised || state.Status != "pending" {
		t.Fatalf("revised review: %+v %q", state.Revision, state.Status)
	}

	if got := request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, before, run.RunID), 409); !strings.Contains(got, "revised") {
		t.Fatalf("stale approval: %q", got)
	}
	if n := countRows(t, a, `SELECT count(*) FROM activation_intents WHERE candidate_commit=?`, before.Candidate.CandidateCommit); n != 0 {
		t.Fatalf("activation intents after refused approval: %d", n)
	}
	if n := countRows(t, a, `SELECT count(*) FROM approvals WHERE id=?`, before.Candidate.CandidateCommit); n != 0 {
		t.Fatalf("approvals after refused approval: %d", n)
	}
	activeAfter, errAfter := activator.Active(t.Context(), before.Candidate.Scheme)
	if activeAfter != activeBefore || !errors.Is(errAfter, sql.ErrNoRows) {
		t.Fatalf("active pointer moved by refused approval: %q %v", activeAfter, errAfter)
	}
	candidateAfter, err := a.history.Candidate(t.Context(), before.Candidate.Branch)
	if err != nil || candidateAfter.CandidateCommit != candidateBefore.CandidateCommit ||
		candidateAfter.BaseCommit != candidateBefore.BaseCommit || candidateAfter.Branch != candidateBefore.Branch {
		t.Fatalf("candidate changed by refused approval: %+v %v", candidateAfter, err)
	}
	if state := reviewOf(t, s, "/api/review"); state.Status != "pending" || state.Candidate.CandidateCommit != before.Candidate.CandidateCommit {
		t.Fatalf("draft moved after refused approval: %q", state.Status)
	}
	src, err := a.active().monitor.Find(t.Context(), e.Source)
	if err != nil || src.Text != quote {
		t.Fatalf("cited evidence changed: %v %q", err, src.Text)
	}
	if text, err := a.active().monitor.VerifiedPassage(src, a.active().archive); err != nil || text != quote {
		t.Fatalf("verified cited passage: %q %v", text, err)
	}
	raw, err := a.active().archive.Read(e.Source)
	if err != nil || !strings.Contains(string(raw), quote) || strings.Contains(string(raw), revisedQuote) {
		t.Fatalf("cited archive bytes changed: %v", err)
	}
	// A second identical approval must refuse promptly, not park on a
	// leaked freeze from the first refusal's release path.
	if got := request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, before, run.RunID), 409); !strings.Contains(got, "revised") {
		t.Fatalf("second stale approval: %q", got)
	}
}

// Approval section held (paused submission): the test holds the same
// FreezeRevisions the approval path acquires, because the activator is
// constructed in production code with no pause injection point — the
// freeze is the critical section, so holding it simulates a submission
// paused between its freshness check and its durable approval. A
// racing monitor refresh fetches the revised page but must not commit
// a new pending version until the freeze is released.
func TestFreezeBlocksMonitorRecordUntilRelease(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	w := &armedTransport{inner: o, fetched: make(chan struct{})}
	a, s := openAtomicApproval(t, t.TempDir(), w)
	draftRevisable(t, s, "one")
	before := reviewOf(t, s, "/api/review")
	if before.Revision == nil || before.Revision.Revised {
		t.Fatalf("clean review revision: %+v", before.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)

	st := a.active()
	release := st.monitor.FreezeRevisions()
	defer release()

	o.setText(revisedQuote)
	w.armed.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := st.monitor.Refresh(t.Context())
		done <- err
	}()
	select {
	case <-w.fetched:
	case <-time.After(5 * time.Second):
		select {
		case err := <-done:
			t.Fatalf("refresh finished before fetching a release page: %v (PIB fetches %d)", err, w.pib.Load())
		default:
			t.Fatalf("no release page fetched while frozen (PIB fetches %d)", w.pib.Load())
		}
	}
	pibFetches := w.pib.Load()

	// Bounded poll: the fetch signal means record is the next step, so
	// this window gives the racing refresh every chance to commit.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		pending, err := st.monitor.PendingByID(t.Context(), "2069177")
		if err != nil || len(pending) != 1 || pending[0].TextSHA256 != before.Revision.CitedTextSHA256 {
			t.Fatalf("revision committed while frozen: %+v %v", pending, err)
		}
		if got := w.pib.Load(); got != pibFetches {
			t.Fatalf("PIB fetches while frozen: %d, want %d", got, pibFetches)
		}
		select {
		case err := <-done:
			t.Fatalf("refresh finished while frozen: %v", err)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}

	release()
	release() // idempotent
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not finish after release")
	}
	pending, err := st.monitor.PendingByID(t.Context(), "2069177")
	if err != nil || len(pending) != 2 || pending[0].TextSHA256 != before.Revision.CitedTextSHA256 ||
		pending[1].TextSHA256 == pending[0].TextSHA256 || pending[1].SHA256 == before.Revision.CitedSHA256 {
		t.Fatalf("pending after release: %+v %v", pending, err)
	}

	// The lock stays usable for the next approval-shaped freeze.
	releaseAgain := st.monitor.FreezeRevisions()
	releaseAgain()
	releaseAgain()
	if _, err := st.monitor.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Exercise the actual approval handler. The first Inputs call runs after
// the freshness check but before the intent is inserted. Probe the monitor
// lock directly so SQLite writer serialization cannot mask a missing freeze.
func TestApprovalHoldsRevisionFreezeBeforeIntent(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	a, s := openAtomicApproval(t, t.TempDir(), &armedTransport{inner: o, fetched: make(chan struct{})})
	draftRevisable(t, s, "one")
	before := reviewOf(t, s, "/api/review")
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)

	st := a.active()
	activator := st.amendment.Load().activator
	inputs := activator.Inputs
	var once sync.Once
	acquired := make(chan struct{})
	activator.Inputs = func(ctx context.Context) (history.Pins, error) {
		once.Do(func() {
			started := make(chan struct{})
			go func() {
				close(started)
				release := st.monitor.FreezeRevisions()
				release()
				close(acquired)
			}()
			<-started
			select {
			case <-acquired:
				t.Error("another freeze entered while approval was preparing the intent")
			case <-time.After(150 * time.Millisecond):
			}
		})
		return inputs(ctx)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, before, run.RunID), 200)
	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Fatal("competing freeze never acquired after approval")
	}
}

// Approval recorded first: a revision monitored afterwards cannot roll
// it back. The audit trail (approval + intent) is preserved, review
// surfaces the revision alongside the active status, and a restart
// recovers exactly that state without creating a new intent. The
// approval request itself makes no official-source or model requests.
func TestApprovalRecordedFirstSurfacesLaterRevisionAfterRestart(t *testing.T) {
	relaxLiveLimits(t)
	dir := t.TempDir()
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	w := &armedTransport{inner: o, fetched: make(chan struct{})}
	a, s := openAtomicApproval(t, dir, w)
	e := draftRevisable(t, s, "one")
	before := reviewOf(t, s, "/api/review")
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)

	pibFetches, models := w.pib.Load(), o.models.Load()
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, before, run.RunID), 200)
	if got := w.pib.Load(); got != pibFetches {
		t.Fatalf("approval fetched the official source: %d, want %d", got, pibFetches)
	}
	if got := o.models.Load(); got != models {
		t.Fatalf("approval called the model: %d, want %d", got, models)
	}
	if n := countRows(t, a, `SELECT count(*) FROM activation_intents WHERE candidate_commit=?`, before.Candidate.CandidateCommit); n != 1 {
		t.Fatalf("activation intents after approval: %d", n)
	}
	if active, err := a.active().amendment.Load().activator.Active(t.Context(), before.Candidate.Scheme); err != nil || active != before.Candidate.CandidateCommit {
		t.Fatalf("active after approval: %q %v", active, err)
	}

	o.setText(revisedQuote)
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)
	state := reviewOf(t, s, "/api/review")
	if state.Status != "active" || state.Revision == nil || !state.Revision.Revised ||
		state.Revision.CitedSHA256 != e.Source || state.Revision.LatestSHA256 == e.Source ||
		state.Candidate.CandidateCommit != before.Candidate.CandidateCommit {
		t.Fatalf("review after later revision: %+v status %q", state.Revision, state.Status)
	}
	rev := state.Revision

	s.Close()
	a.Close()
	a.db.Close()
	a.history.Close()
	a, s = openAtomicApproval(t, dir, w)
	if got := o.models.Load(); got != models {
		t.Fatalf("model calls across restart: %d, want %d", got, models)
	}
	state = reviewOf(t, s, "/api/review")
	if state.Status != "active" || state.Revision == nil || !state.Revision.Revised ||
		state.Revision.CitedSHA256 != rev.CitedSHA256 || state.Revision.LatestSHA256 != rev.LatestSHA256 ||
		state.Candidate.CandidateCommit != before.Candidate.CandidateCommit {
		t.Fatalf("review after restart: %+v status %q", state.Revision, state.Status)
	}
	if n := countRows(t, a, `SELECT count(*) FROM activation_intents WHERE candidate_commit=?`, before.Candidate.CandidateCommit); n != 1 {
		t.Fatalf("activation intents after restart: %d", n)
	}
	if n := countRows(t, a, `SELECT count(*) FROM approvals WHERE id=?`, before.Candidate.CandidateCommit); n != 1 {
		t.Fatalf("approvals after restart: %d", n)
	}
}

// Storage failure inside the freeze fails closed (503) and releases the
// freeze exactly once: once storage is back, the same approval succeeds
// instead of hanging on a leaked freeze. (The dropped-table variant is
// TestRevisionStorageErrorFailsClosedOnlyAtApproval; renaming instead
// of dropping lets this test restore storage and prove recovery.)
func TestReplayStorageErrorReleasesFreezeAndApprovalRecovers(t *testing.T) {
	a, s, stop := workspace(t, t.TempDir())
	defer stop()
	state := reviewOf(t, s, "/api/review")
	if state.Revision == nil || state.Revision.Revised {
		t.Fatalf("replay review revision: %+v", state.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	body := approveBody(t, state, run.RunID)

	if _, err := a.db.Writer().ExecContext(t.Context(), `ALTER TABLE monitored_documents RENAME TO monitored_documents_hidden`); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve-storage-hidden", body, 503)
	if _, err := a.db.Writer().ExecContext(t.Context(), `ALTER TABLE monitored_documents_hidden RENAME TO monitored_documents`); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve-storage-restored", body, 200)
	if state := reviewOf(t, s, "/api/review"); state.Status != "active" || state.Revision == nil || state.Revision.Revised {
		t.Fatalf("replay approval after recovery: %q %+v", state.Status, state.Revision)
	}
}
