package httpapi

import (
	"context"
	"time"

	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// revisionInfo says whether the monitored text behind a draft's expansion
// citation has since been replaced by different text for the same release.
// CitedPublishedAt/LatestPublishedAt are the release timestamps the source
// states; CitedDiscoveredAt/LatestDiscoveredAt are when this monitor first
// saw each text version. The distinction matters: a publisher may revise a
// page hours after publishing it, keeping (or changing) the stated time.
type revisionInfo struct {
	Revised            bool      `json:"revised"`
	ReleaseID          string    `json:"release_id"`
	URL                string    `json:"url"`
	CitedSHA256        string    `json:"cited_sha256"`
	CitedTextSHA256    string    `json:"cited_text_sha256"`
	CitedPublishedAt   time.Time `json:"cited_published_at"`
	CitedDiscoveredAt  time.Time `json:"cited_discovered_at"`
	LatestSHA256       string    `json:"latest_sha256"`
	LatestTextSHA256   string    `json:"latest_text_sha256"`
	LatestPublishedAt  time.Time `json:"latest_published_at"`
	LatestDiscoveredAt time.Time `json:"latest_discovered_at"`
}

// revisionOf compares the draft's cited release with the latest monitored
// text for the same source, scheme and document. The comparison is read-only
// and by text digest only: the cited evidence stays immutable, and a
// presentation-only page change (same text, new bytes) is recorded by the
// monitor as a duplicate and never counts as a revision.
//
// It returns (nil, nil) when there is nothing to compare: the policy does
// not parse, carries no expansion citation, or the cited digest is not a
// pending monitored document of this state's monitor. The last case covers
// legacy and synthetic candidates (and sandbox fixtures that store testdata
// policies directly); approval's own evidence verification remains the gate
// for those. Any other storage error is propagated so a caller at the
// approval point fails closed instead of approving sight unseen. Callers
// that need the check and a following durable decision to be atomic with
// respect to monitored revisions freeze them around this read (approve).
func revisionOf(ctx context.Context, st *schemeState, candidate history.Candidate) (*revisionInfo, error) {
	if st == nil || st.monitor == nil {
		return nil, nil
	}
	p, err := policy.Parse(candidate.NewPolicy)
	if err != nil {
		return nil, nil
	}
	expansion, ok := p.Evidence["expansion"]
	if !ok || expansion.SourceSHA256 == "" {
		return nil, nil
	}
	cited, err := st.monitor.Find(ctx, expansion.SourceSHA256)
	if err != nil {
		// The monitor's not-found sentinel is unexported, so distinguish a
		// missing cited document from a storage failure by probing History:
		// a pending row with this digest means Find failed for another
		// reason, and that error is worth propagating. This probe stays on
		// History because PendingByID is keyed by document ID, which is
		// unknown when the by-digest Find has failed; it runs only on that
		// error/not-found path, never on the monitored steady path below.
		historyDocs, herr := st.monitor.History(ctx)
		if herr != nil {
			return nil, herr
		}
		for _, d := range historyDocs {
			if d.SHA256 == expansion.SourceSHA256 && d.Status == monitor.Pending {
				return nil, err
			}
		}
		return nil, nil
	}
	// Both schemes share one monitor database in live mode, and document IDs
	// are only unique within a source's namespace. Only rows this scheme's
	// source calls canonical may stand for the cited release, exactly as the
	// inbox filters them; a colliding ID from the other scheme in the same
	// tables must not read as a revision of this draft.
	source := st.scheme.Source()
	if source != nil && !source.Canonical(cited.ID, cited.URL) {
		return nil, nil
	}
	pending, err := st.monitor.PendingByID(ctx, cited.ID)
	if err != nil {
		return nil, err
	}
	// PendingByID is rowid-ascending and pending-only (metadata, no passage
	// text), so the last canonical row for this document is the latest
	// readable text. Duplicate (presentation-only) and resolved rows carry
	// no newer text and are excluded by the query itself. This targeted
	// probe replaces a full History scan on every review/approval.
	latest := cited
	for _, d := range pending {
		if source != nil && !source.Canonical(d.ID, d.URL) {
			continue
		}
		latest = d
	}
	return &revisionInfo{
		Revised:            latest.TextSHA256 != cited.TextSHA256,
		ReleaseID:          cited.ID,
		URL:                cited.URL,
		CitedSHA256:        cited.SHA256,
		CitedTextSHA256:    cited.TextSHA256,
		CitedPublishedAt:   cited.PublishedAt,
		CitedDiscoveredAt:  cited.DiscoveredAt,
		LatestSHA256:       latest.SHA256,
		LatestTextSHA256:   latest.TextSHA256,
		LatestPublishedAt:  latest.PublishedAt,
		LatestDiscoveredAt: latest.DiscoveredAt,
	}, nil
}
