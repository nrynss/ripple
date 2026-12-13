# Live monitoring results, 13 December 2026

Recorded for [T8.3](https://github.com/nrynss/ripple/issues/51) with the built
service in live mode and its default [limits](operations.md#check-the-official-source).
It ran on loopback with no provider keys, a disposable reviewer and a new data
directory. Times are in India, UTC+5:30.

The service was restarted several times that night for new builds. Commit `f8723db`
ran from 01:27 and found the release. Commit `14ca4c4`, which added the gap between
single reads and the wait after a 429, ran the restart checks below.

## A real release

Scheduled checks from 00:56 read the official listing, which was empty until PIB
published its first release of the day. The 03:57 check found it. No one asked for it.

| | Listing | Release |
|---|---|---|
| Canonical URL | [allRel.aspx](https://www.pib.gov.in/allRel.aspx?lang=1&reg=3) | [PRID 2348952](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2348952&lang=1&reg=3) |
| Document ID | None | `2348952` |
| Published | Not applicable | 03:29 |
| Retrieved | 05:03:24 | 03:57:06 |
| SHA-256 of the page | `6028ed04ed09a00cbc7af92fca865a89b7bbea45deaf4002e571012d4a68aedb` | `51e5fc43c7ce848769d1f36751d2fedc7ecc8dbd205cfa454510c9b741c73dbb` |
| SHA-256 of the text | Not applicable | `634caf23374e05a6bc85d1fd033f26aa14d2f79859cf6716cdae6dc39633fe7b` |
| Status | `ok`, one release listed | `pending` |

The listing column is the read at 05:03:24. The release is about a trade agreement, so
it only shows that monitoring works. No model was called and nothing was proposed.

## Restarts

| Time | What was done | Result |
|---|---|---|
| 05:02:11 | Restarted the service | Listing read, 0 new. The release was not read again. |
| Seconds later | Asked for a check | 429 with `Retry-After: 53`. No request was sent. |
| 05:03:24 | Restarted after marking the release as last read more than six hours earlier | Release read again, 0 new |

The last read returned different bytes, with SHA-256
`451cdc385a6d05366cd724f733418faa0f8ba6c91881d6e8d7280b7630d8c77c`, and the same
text. It was stored as `duplicate`, so one `pending` release remained.

## Inboxes

In Chrome, the live inbox was labelled **Live** and showed "1 release listed · 0
new", the last check time and the release. A separate replay workspace was labelled
**Historical replay** and showed only the archived PM-JAY release. Replay also
started and answered a check in a network namespace with only loopback.

## Revised releases

Added 13 December 2026. A draft keeps citing the exact archived text it was
extracted from, and that evidence never changes. When the monitor later reads
different text for the same release, the rule review warns before approval:
it shows the published and first-seen times and the text digests for both
the cited and the newer text. Both inspect links open the same live release
page, which now serves the revised text; the archived cited bytes are
identified by their digest and the quoted passage in the evidence. The
comparison is by extracted text, so a page that only changes its layout or
furniture is recorded as a duplicate and does not warn. Approval rechecks
the cited release at submission and refuses (409) if the text has been
revised, leaving the draft pending and its audit history untouched, so a
revision monitored before submission is always caught, even from a tab
opened earlier. The final check and recording the approval are atomic
with respect to monitored revisions: approval freezes revision recording
from the check until the approval is durable, so a revision monitored in
the same instant either commits first, and the approval is refused, or
waits until the freeze lifts, and the already-recorded approval stands
with the later revision still reported in review. No network request is
made while the freeze is held — evidence verification reads only the
local archive and database — and a revision recorded after an approval
never rolls it back, including across a restart: recovery resumes only
approvals already recorded, and review keeps reporting the revision
beside the active approval. If the revision check itself fails, review and
assistant reads proceed without the warning information, while approval fails closed
(503). Preview runs and extraction are not blocked by a revision. The way
forward is to redraft from the latest release in the inbox. Historical
replay is unaffected: its recorded excerpt has no newer monitored text.

## What the real site does

- Every page has the ETag `XXXXXXXX`. A request with that ETag returned the full page, so conditional reads save nothing today. Ripple ignores that value.
- Page bytes differ on every read, so Ripple compares the extracted text.
- The listing covers the current day in India and starts empty at midnight.

Replacements, unavailable pages, extraction failures, 429 replies, cancellation and
valid conditional reads are covered by offline tests of the
[monitor](../internal/monitor) and the [service](../internal/httpapi/monitoring_test.go).
