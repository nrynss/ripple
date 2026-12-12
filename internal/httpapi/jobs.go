package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/nrynss/keel/job"
	"github.com/nrynss/keel/job/sqlitestore"
	"github.com/nrynss/keel/stream"
	"github.com/nrynss/ripple/internal/mcp"
	"github.com/nrynss/ripple/internal/policy"
)

// Snapshot contains no case identifiers, provider output, or raw errors.
// Revisions are fixed lifecycle positions, independent of broker cursor IDs.
type Snapshot struct {
	RunID    string               `json:"run_id"`
	Revision int                  `json:"revision"`
	Status   string               `json:"status"`
	Stage    string               `json:"stage"`
	Mode     string               `json:"mode"`
	Counts   map[policy.Group]int `json:"counts,omitempty"`
}

func snapshot(rec job.Record, mode string) Snapshot {
	s := Snapshot{RunID: rec.ID, Mode: mode, Status: string(rec.Status), Stage: string(rec.Status), Revision: 6}
	switch rec.Status {
	case job.StatusRunning:
		s.Revision, s.Stage = 1, "starting"
		switch rec.Progress.Stage {
		case "staging":
			s.Revision, s.Stage = 2, "staging"
		case "running":
			s.Revision, s.Stage = 3, "running"
		case "collected":
			s.Revision, s.Stage = 4, "collected"
		case "verifying":
			s.Revision, s.Stage = 5, "verifying"
		}
	case job.StatusDone:
		if json.Unmarshal(rec.Data, &s.Counts) != nil {
			s.Status, s.Stage = "failed", "failed"
		}
	case job.StatusInterrupted:
	default:
		s.Status, s.Stage = "failed", "failed"
	}
	return s
}

func (s Snapshot) event() stream.Event {
	name := s.Status
	if name == "running" {
		name = "progress"
	}
	return stream.Event{Name: name, Data: s, Terminal: name != "progress"}
}

// Keel's internal progress stream can publish before SetProgress. A separate
// public broker exposes only committed, allowlisted projections.
type records struct {
	*sqlitestore.Store
	mode   string
	broker *stream.Broker
	active sync.WaitGroup
}

func (s *records) SetProgress(ctx context.Context, rec job.Record) error {
	if err := s.Store.SetProgress(ctx, rec); err != nil {
		return err
	}
	s.broker.Publish(rec.ID, snapshot(rec, s.mode).event())
	return nil
}

func (s *records) Finish(ctx context.Context, rec job.Record) error {
	// Open interrupts unfinished records before serving. Those jobs belong
	// to a previous process and are never restarted automatically.
	if rec.Status != job.StatusInterrupted {
		defer s.active.Done()
	}
	if err := s.Store.Finish(ctx, rec); err != nil {
		return err
	}
	s.broker.Publish(rec.ID, snapshot(rec, s.mode).event())
	return nil
}

func (a *API) start(ctx context.Context, user Reviewer, key string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return "", errors.New("shutting down")
	}
	var id string
	err := a.db.Reader().QueryRowContext(ctx, `SELECT id FROM preview_owners WHERE tenant=? AND reviewer=? AND request_key=?`, user.Tenant, user.ID, key).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	if !a.hasAmendment() {
		return "", noAmendment
	}
	if a.runner.Provider == nil {
		return "", mcp.Unavailable("sandbox is not available")
	}
	candidate := a.current() // a reviewer may replace it while this runs
	// Start only enqueues the job. Do not allocate before committing its
	// owner and idempotency binding. Close releases the worker on failure.
	ready := make(chan string, 1)
	defer close(ready)
	a.records.active.Add(1)
	// The provider can be withdrawn while this run is active.
	runner := *a.runner
	id, err = a.jobs.Start(ctx, func(ctx context.Context, progress func(job.Progress)) ([]byte, error) {
		id, ok := <-ready
		if !ok {
			return nil, errors.New("preview not reserved")
		}
		work := a.workloadOf(candidate, id)
		result, err := runner.Run(ctx, work, func(stage string) { progress(job.Progress{Stage: stage}) })
		if err != nil {
			a.settleSandbox(&runner)
			return nil, errors.New("preview failed")
		}
		progress(job.Progress{Stage: "verifying"})
		manifest, err := runner.Verify(ctx, work, result)
		if err != nil {
			return nil, errors.New("preview unverified")
		}
		return json.Marshal(manifest.Report.Comparison.Counts)
	})
	if err != nil {
		a.records.active.Done()
		return "", err
	}
	if _, err = a.db.Writer().ExecContext(context.WithoutCancel(ctx), `INSERT INTO preview_owners(id,tenant,reviewer,request_key) VALUES(?,?,?,?)`, id, user.Tenant, user.ID, key); err != nil {
		return "", err
	}
	ready <- id
	return id, nil
}

func (a *API) ownedRun(ctx context.Context, user Reviewer, id string) (Snapshot, error) {
	var found int
	err := a.db.Reader().QueryRowContext(ctx, `SELECT 1 FROM preview_owners WHERE id=? AND tenant=? AND reviewer=?`, id, user.Tenant, user.ID).Scan(&found)
	if err != nil {
		return Snapshot{}, err
	}
	rec, err := a.records.Get(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	return snapshot(rec, a.mode), nil
}

func (a *API) run(w http.ResponseWriter, r *http.Request, user Reviewer) {
	id := r.PathValue("id")
	if id == "" {
		err := a.db.Reader().QueryRowContext(r.Context(), `SELECT id FROM preview_owners WHERE tenant=? AND reviewer=? ORDER BY rowid DESC LIMIT 1`, user.Tenant, user.ID).Scan(&id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s, err := a.ownedRun(r.Context(), user, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if r.Pattern == "GET /api/runs/{id}/events" {
		broker := a.records.broker
		if s.Status != "running" {
			// Recreate a terminal stream after a restart or retention expiry.
			broker = stream.New(stream.Config{})
			broker.Publish(id, s.event())
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		broker.ServeTopicSnapshot(terminalWriter{w, cancel}, r.WithContext(ctx), id)
		return
	}
	respond(w, http.StatusOK, s)
}

// Keel retains a final event for late subscribers but leaves already-live
// subscriptions open. wire.WriteEvent writes one complete frame per call.
// End our subscription once that frame has been handed to the HTTP writer.
// ServeTopicSnapshot flushes each frame before polling the context again.
type terminalWriter struct {
	http.ResponseWriter
	cancel context.CancelFunc
}

func (w terminalWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w terminalWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if bytes.HasPrefix(p, []byte("event: done\n")) || bytes.HasPrefix(p, []byte("event: failed\n")) || bytes.HasPrefix(p, []byte("event: interrupted\n")) {
		w.cancel()
	}
	return n, err
}
