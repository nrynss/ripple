package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/nrynss/ripple/internal/mcp"
	"github.com/nrynss/ripple/internal/monitor"
)

// Scheduled polling, the inbox and assistants share these limits on requests to
// PIB. The deadline stays under the 100 seconds a proxy may wait for a reply.
var liveLimits = monitor.Limits{
	Interval: time.Minute,
	Deadline: time.Minute,
	Releases: 20,
	Pause:    time.Second,
	Recheck:  6 * time.Hour,
}

const inboxSize = 50

const sourceFailed = mcp.Unavailable("the official source could not be checked")

// watcher owns the context of every source check. A closed browser tab must not
// abandon a check halfway, but shutdown must stop it.
type watcher struct {
	ctx   context.Context
	stop  context.CancelFunc
	every time.Duration
	done  sync.WaitGroup
}

// startMonitoring prepares manual checks in both modes. It polls only in live
// mode, and only if the operator set an interval.
func (a *API) startMonitoring(ctx context.Context, every time.Duration) {
	a.watch.ctx, a.watch.stop = context.WithCancel(ctx)
	if a.mode != ModeLive || every <= 0 {
		return
	}
	a.watch.every = every
	a.watch.done.Go(func() {
		_ = a.monitor.Poll(a.watch.ctx, every, func(found []monitor.Document, err error) {
			if _, limited := errors.AsType[monitor.Limited](err); limited {
				return // a manual check has just run
			}
			slog.Info("official source checked", "new", len(found), "error", err)
		})
	})
}

func (a *API) stopMonitoring() {
	a.watch.stop()
	a.watch.done.Wait()
}

type sourceDocument struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	SHA256       string    `json:"sha256"`
	Status       string    `json:"status"`
	Excerpt      string    `json:"excerpt"`
	PublishedAt  time.Time `json:"published_at,omitzero"`
	DiscoveredAt time.Time `json:"discovered_at"`
}

type sourceView struct {
	Mode         string           `json:"mode"`
	EverySeconds int              `json:"every_seconds"` // zero when nothing is scheduled
	LastCheck    *monitor.Check   `json:"last_check"`
	Documents    []sourceDocument `json:"documents"`
}

func (a *API) source(ctx context.Context) (sourceView, error) {
	v := sourceView{Mode: a.mode, EverySeconds: int(a.watch.every.Seconds()), Documents: []sourceDocument{}}
	var err error
	if v.LastCheck, err = a.monitor.LastCheck(ctx); err != nil {
		return v, err
	}
	docs, err := a.monitor.Recent(ctx, inboxSize)
	for _, d := range docs {
		v.Documents = append(v.Documents, sourceDocument{d.ID, d.URL, d.SHA256, d.Status, d.Text, d.PublishedAt, d.DiscoveredAt})
	}
	return v, err
}

// checkSource runs one check for any caller. A partial check still returns what
// it found, with its failures counted in the last check.
func (a *API) checkSource(ctx context.Context) (sourceView, error) {
	_, failure := a.monitor.Refresh(a.watch.ctx)
	if limited, ok := errors.AsType[monitor.Limited](failure); ok {
		return sourceView{}, limited
	}
	v, err := a.source(ctx)
	if err != nil {
		return v, err
	}
	if failure != nil {
		slog.Warn("official source check failed", "error", failure)
		if v.LastCheck == nil || v.LastCheck.Outcome != monitor.Partial {
			return v, sourceFailed
		}
	}
	return v, nil
}

func (a *API) assistantCheck(ctx context.Context) (any, error) {
	v, err := a.checkSource(ctx)
	if _, limited := errors.AsType[monitor.Limited](err); limited {
		return nil, mcp.Unavailable("the official source is being checked or was checked in the last minute")
	}
	if err != nil {
		return nil, sourceFailed
	}
	return v, nil
}

func (a *API) documents(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	read := a.source
	if r.Method == "POST" {
		read = a.checkSource
	}
	v, err := read(r.Context())
	if limited, ok := errors.AsType[monitor.Limited](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		http.Error(w, "the official source was checked recently", 429)
		return
	}
	if err != nil {
		http.Error(w, "monitor unavailable", 503)
		return
	}
	respond(w, 200, v)
}
