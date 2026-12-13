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
	Single:   3 * time.Second,
	BackOff:  10 * time.Minute,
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

// Polling is per scheme state: activateState starts the active scheme's
// poller and deactivation stops it, so only the active scheme is ever polled
// (see docs/schemes.md on the shared monitor_checks row).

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

func (a *API) source(ctx context.Context, st *schemeState) (sourceView, error) {
	every := time.Duration(0)
	if w := st.watch.Load(); w != nil {
		every = w.every
	}
	v := sourceView{Mode: a.mode, EverySeconds: int(every.Seconds()), Documents: []sourceDocument{}}
	var err error
	if v.LastCheck, err = st.monitor.LastCheck(ctx); err != nil {
		return v, err
	}
	docs, err := st.monitor.Recent(ctx, inboxSize)
	// Both schemes' documents coexist in the shared monitor tables, keyed by
	// mode only. The inbox shows only documents canonical for this scheme's
	// source, so a switch never mixes another scheme's releases in.
	source := st.scheme.Source()
	for _, d := range docs {
		if source != nil && !source.Canonical(d.ID, d.URL) {
			continue
		}
		v.Documents = append(v.Documents, sourceDocument{d.ID, d.URL, d.SHA256, d.Status, d.Text, d.PublishedAt, d.DiscoveredAt})
	}
	return v, err
}

// checkSource runs one check for any caller. A partial check still returns what
// it found, with its failures counted in the last check.
func (a *API) checkSource(ctx context.Context, st *schemeState) (sourceView, error) {
	watchCtx := ctx
	if w := st.watch.Load(); w != nil && w.ctx != nil {
		watchCtx = w.ctx
	}
	_, failure := st.monitor.Refresh(watchCtx)
	if limited, ok := errors.AsType[monitor.Limited](failure); ok {
		return sourceView{}, limited
	}
	if failure != nil {
		slog.Warn("official source check failed", "error", failure)
		if _, partial := errors.AsType[monitor.Incomplete](failure); !partial {
			return sourceView{}, sourceFailed
		}
	}
	return a.source(ctx, st)
}

func (a *API) assistantCheck(ctx context.Context) (any, error) {
	v, err := a.checkSource(ctx, a.active())
	if _, limited := errors.AsType[monitor.Limited](err); limited {
		return nil, mcp.Unavailable("the official source cannot be checked again yet")
	}
	if err != nil {
		return nil, sourceFailed
	}
	return v, nil
}

func (a *API) documents(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	read := a.source
	if r.Method == "POST" {
		read = a.checkSource
	}
	v, err := read(r.Context(), st)
	if limited, ok := errors.AsType[monitor.Limited](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		http.Error(w, "the official source cannot be checked again yet", 429)
		return
	}
	if err != nil {
		http.Error(w, "monitor unavailable", 503)
		return
	}
	respond(w, 200, v)
}
