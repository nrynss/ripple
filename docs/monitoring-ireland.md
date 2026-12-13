# Irish Department of Health monitoring, 13 December 2026

Recorded for [T9.5](https://github.com/nrynss/ripple/issues/66). This note
records dated digests of real gov.ie reads and maps the issue's "done when"
bullets to offline tests. It holds no workspace, reviewer or provider data.
The digests identify the reads below; gov.ie pages can vary between reads,
so a different digest later is expected and is not by itself a change Ripple
acts on — the monitor compares extracted text, as it does for PIB.

**Addendum (#67, 13 December 2026):** Ireland is now registered in
`Builtin`, with its manifest, reviewed rule and `IrishReplay` recording.
The probe record below remains the #66 history of the same day. App
workspace selection still chooses PM-JAY only (`Get(PMJAY)` in
`internal/app/routes.go`; selection between schemes is
[#68](https://github.com/nrynss/ripple/issues/68) — superseded by #68, which
landed runtime scheme selection), and the web live form
and discovery `VerifyRelease` remain PIB-shaped; those are prerequisites
for a live Irish workspace, not for registration.

**Addendum (#68, 13 December 2026):** reviewers can now switch the active
scheme at runtime (`POST /api/scheme`; the app still defaults to PM-JAY),
so Ireland is selectable in the app and replay. The web live form takes a
generic release identifier and links use server-provided canonical URLs;
discovery `VerifyRelease` remains PIB-shaped (plus the one pinned Irish
statute-book URL).

## Real source reads

All three reads were `200` on 13 December 2026, with a browser user agent
over Go HTTP/1.1 (see the WAF note below). They were probes of the public
site, not a live Ripple workspace: no Irish scheme was registered yet. The
adapter was also run end to end through the monitor against the live site
on 13 December 2026 (throwaway store, no workspace): the check recorded
`ok`, listed the same three releases and found all three pending, and the
November release's page digest matched the table above.

| Page | URL | Bytes | SHA-256 |
|---|---|---:|---|
| Department listing | [Department of Health](https://www.gov.ie/en/department-of-health/) | 401075 | `ad93149c11064505bdb677ec3aa3d463624b724aef15f2af14ed2271c86df584` |
| Historical release | [Minister for Health encourages families…](https://www.gov.ie/en/department-of-health/press-releases/minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7/) | 342125 | `642fe4e6bed4145e7ae4d3c2509269f1ff04f54a877f90ed9439d7a46951c04d` |
| Current release | [November Waiting List Figures](https://www.gov.ie/en/department-of-health/press-releases/november-waiting-list-figures/) | 339527 | `08799d89dec99f91622821564eb3c48832d3423dd8c4e71ef0416dd89f079882` |

The historical release is the same release pinned as plain text for
[T9.1](https://github.com/nrynss/ripple/issues/63). Its page carries an
`<h1>` title, a `Published on:` list item whose `<time datetime>` is
`2023-08-11T08:00:00+01:00`, and its body in a `<div class="rich-text">`.
Those three anchors are what the adapter extracts; the current release and
the offline fixtures use the same shape.

## Listing choice and WAF behaviour

The former listing,
`https://www.gov.ie/en/department-of-health/press-releases/`, now replies
`302` to a generic `/en/search/?category=Press+Release` search. That search
is not scoped to the Department of Health, so it is not the listing. The
adapter instead polls the department page — the "Press Releases" section
there links the department's latest releases, which the adapter accepts
only under `/en/department-of-health/press-releases/<slug>/` on
`www.gov.ie` over HTTPS.

gov.ie sits behind an AWS WAF ("Human Verification" challenges). Probed on
13 December 2026:

| Client | Result |
|---|---|
| Go default user agent | `403` |
| Descriptive user agent (`Ripple/0.1`) | `403` |
| Go HTTP/2 with a browser user agent | `405` |
| Go HTTP/1.1 (HTTP/2 disabled) with a browser user agent | `200` |

So the Irish source sends a browser user agent and the monitor disables
HTTP/2 for it (`Source.HTTP1Only`), including pinning TLS ALPN to
`http/1.1` — a cloned default transport otherwise still offers `h2` by
ALPN, and gov.ie then answers in HTTP/2 frames the HTTP/1.1 client cannot
read (seen live, then fixed and re-verified). This reads public pages only;
it does not bypass any sign-in. If the WAF changes its challenge, fetches
will fail visibly (the check records the failure) rather than record wrong
evidence.

## Historical replay pin

Replay is separate from the live listing: a current listing need not
include the historical release, and the replay listing contains only the
pinned release at or after its published instant.

| Pin | Value |
|---|---|
| Plain-text digest | `5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2` |
| Bytes | `testdata/policy/ireland/doh-release-2023.txt` — browser print plus `pdftotext`, retrieved 12 December 2026 under #63 (see [sources-ireland](sources-ireland.md)) |
| Published instant | `2023-08-11T08:00:00+01:00`, from the live page's `<time datetime>` read above |

`IrishReplay` serves the plain-text pin for that release only; any other
destination is an error, mirroring `PMJAYReplay` for PIB.

## What the offline tests prove

Tests run offline by default and use synthetic gov.ie-shaped fixtures, not
the 300 KB live pages. Run them with
`go test ./internal/monitor/ ./internal/scheme/ ./internal/agent/`.

| Done-when bullet | Test |
|---|---|
| Replay the pinned historical amendment separately with an injected clock; before the instant nothing is listed, after it the pinned release is pending with the pinned text, digest and published instant; restart deduplicates | `TestIrishReplayAcrossRestart` |
| Restart deduplication and independent restarts | `TestIrishReplayAcrossRestart`, `TestSourceIndependentCursors` |
| Only department press links are fetched, from canonical URLs, with the Irish user agent; other-department, other-host, plain-HTTP and bare-index links are ignored; a duplicated link fetches once | `TestIrishLiveListingAndExtraction` |
| Replacement preservation: a cited release stays pending and verifiable after a revision, a presentation-only change is a duplicate, and restored text is a new change beside the revision | `TestIrishReplacementPreservation` (PIB's `TestCitedReleaseStaysPending` is unchanged) |
| Malformed markup: a release without a rich-text body and a listing with no release links each become one review item | `TestIrishMalformedMarkup` |
| Extraction failures (missing/empty `<h1>`, missing `Published on:` item, its `<time>` without `datetime`, an unparseable datetime, non-UTF8 bytes) each become one review item; the pinned plain text read live is not a verified release; an Irish replay is refused for the default PIB source and outside replay mode | `TestIrishExtractionFailures`, `TestIrishLiveReleaseRejectsPinnedText`, `TestIrishReplaySourceMismatch` |
| Redirects are refused and never followed off-origin | `TestIrishRedirectRefused` |
| Cancellation during a check leaves it `interrupted` | `TestIrishCancellation` |
| Extraction failure / evidence reuse: an Irish document is refused by the PIB monitor, a PIB document by the Irish monitor, and a forged canonical URL by its own monitor | `TestCrossSchemeVerificationRefused` |
| Slug and origin strictness (invalid slugs rejected as extraction failures; non-canonical and off-origin URLs are not canonical) | `TestIrishSlugAndOrigin` |
| Evidence and instructions route by scheme, with no PIB change: the Irish adapter supplies its programme, topic and recorded date and the gov.ie source; PIB still routes to `monitor.PIB`; Ireland is registered (#67) | `TestIrishAdapterRegistered`, `TestBuiltin` in `internal/scheme` |
| Instructions are bound to their monitor source: PM-JAY instructions refuse an Irish monitor's pending release at the source stage without drafting | `TestCrossSchemeInstructionsRefused` in `internal/agent` |
| Independent cursors: PIB and Irish monitors sharing one store keep separate `monitor_state` rows for their listing URLs, and both find nothing new after restart | `TestSourceIndependentCursors` |

PIB behaviour is covered by the pre-existing monitor, agent and httpapi
suites, which pass unchanged apart from the `VerifiedPassage` call-site
move from the document to the monitor that owns the source. The
`errExtract`/`errBackOff` wording was generalised from PIB-specific text
to name no publisher; no consumer asserted the old PIB text.

## Limits

- **The department page is not a feed.** On 13 December 2026 its Press
  Releases section linked three releases. If more releases than the
  section shows are published between polls, the earliest can leave the
  page unseen; the monitor's carry of already-seen unread releases cannot
  recover a release it never saw. Poll frequency bounds, but does not
  remove, this risk.
- **Slugs are strict.** Only `^[a-z0-9]+(?:-[a-z0-9]+)*$` (up to 200
  characters) is accepted. A future gov.ie slug with percent-encoding,
  unicode, underscores or a double hyphen fails the whole listing into a
  review item — deliberately, as a malformed PIB `PRID` does — until the
  adapter is reviewed and updated.
- **Extraction trusts the current markup anchors**: the first `<h1>`, the
  first `Published on:` item's `<time datetime>`, and the first
  `div.rich-text`. A layout change yields review items, not silent text,
  but if gov.ie ever places another rich-text block first, the body would
  be that block until the adapter changes.
- **Live Irish selection landed in #68, with one remainder.** Ireland is
  registered in `Builtin` with its reviewed rule and `IrishReplay`
  recording, and reviewers switch to it at runtime (`POST /api/scheme`;
  PM-JAY remains the app default). Discovery's Wellknown retrieval
  (`VerifyRelease` in `internal/discovery/retrieve.go`) still accepts
  only PIB release URLs plus the one pinned Irish statute-book URL, so a
  live Irish release cannot yet be cross-checked that way; generalising
  it is a prerequisite for that check, not for selecting the scheme.
- **One active scheme at a time.** `monitor_checks`, `monitor_pending`,
  `monitored_documents` and `History`/`Recent` are keyed by mode only, so
  the cursor test proves independence at the `monitor_state` level in a
  shared store. The workspace polls only the active scheme's source, the
  inbox filters documents to that source's canonical URLs, and the
  shared `monitor_checks` row shows the most recent check by whichever
  scheme was active (see [schemes](schemes.md)). A purely numeric Irish
  slug in a shared DB could still cross-carry in `carry()` (pending IDs
  are keyed by mode only); the canonical inbox filter keeps it out of
  the other scheme's view.
- **Entry points outside the Go monitor are now generic.** The Go
  amendment endpoint validates a release ID through the scheme's source
  (`Source().DocumentURL`), the web live form asks for a generic
  "Release ID", extraction and monitor links use server-provided
  canonical URLs, and `sourceURL()` accepts any HTTPS publisher URL.
  Discovery's `VerifyRelease` is the remaining PIB-shaped entry point
  noted above.
