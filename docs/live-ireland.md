# Live Ireland trace, 13 December 2026 — blocked at extraction review

Recorded for [T9.9](https://github.com/nrynss/ripple/issues/71). The gated
live trace in [`tests/e2e/live_ireland_test.go`](../tests/e2e/live_ireland_test.go)
proves the Wellknown sponsor live, today, against two official Irish sources.
It then stops at extraction: in the remediation run recorded below, both the
pinned-text attempt (stage 3a) and the new live-HTML attempt (stage 3b)
produced a draft that passed the local citation checks on its repair attempt,
and both were then refused by the independent model review. No reviewed
candidate was selected, so nothing was committed, no sandbox was created, and
the approval, sandbox, impact, draft and in-product stages were not reached.
[T9.9](https://github.com/nrynss/ripple/issues/71) therefore stays open on
those bullets. Nothing below substitutes a fixture for a live call, and no
assert was weakened and no prompt was changed to get past the refusal.

Provenance stays distinct throughout:

- Stage 3a's amendment source is the **pinned historical release** text
  (`pinned-txt`), SHA-256
  `5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2`, read
  through the historical replay monitor, exactly as in the offline replay.
  It is labelled historical everywhere.
- Stage 3b's amendment source is the **live official HTML** (`live-official-html`):
  the exact bytes from the stage 2 freshness fetch (SHA-256
  `642fe4e6bed4145e7ae4d3c2509269f1ff04f54a877f90ed9439d7a46951c04d`),
  served to a historical-replay monitor by a custom test transport that
  answers only the Irish listing URL and the canonical release URL and
  errors on anything else. The clock is fixed at
  2026-12-13, after publication. The HTML body itself is not embedded in
  the manifest or here; only digests are recorded.
- The Wellknown discovery, the official-source freshness fetches and the
  FetchRouter tool calls are **live and current**.
- The model calls are **live and current**, at zero cost. No sandbox was
  created by these runs, so there is no Sandcovery receipt to record.

The remediation [preflight](credentials.md#check-readiness) at 14:24 UTC,
before the recorded run, found `subq-savant-1.4-free` listed, free and without
training (paid allowance used: rolling 0%, weekly 0%, monthly 61%), the
Sandcovery key accepted, and anonymous Wellknown search answering HTTP 200.
Both owner confirmations in [confirmations.json](../deploy/confirmations.json)
are dated 2026-12-12. Preflight exited 1 only because `RIPPLE_HOST` is not
set, which this trace does not use.

One complete gated remediation run (manifest stamped 14:24:13 UTC) recorded
both extraction attempts and stopped at stage 3b, per the trace design: a
stage 3b refusal is recorded and stops the trace without reaching downstream
stages. The Wellknown digests below are identical to the two earlier runs
recorded in the previous version of this document (manifests stamped
14:05:52 UTC and 14:11:03 UTC), which failed at extraction with reason
`invalid citation` on the pinned text alone. This remediation added stage 3b
(test harness only; no production code changed) to test whether extraction
from the live official HTML behaves differently. It does get further — see
[Blockers](#blockers) — but the independent review still refuses.

## Sponsor receipt: Wellknown

The trace searches Wellknown anonymously for the `fetch` capability over
MCP, inspects the live declarations, and only then calls the pinned tool.
Discovery alone does not qualify: each result below is an actual invocation
checked against a fresh direct fetch of the official source.

| Item | Value |
|---|---|
| Query | capability `fetch`, protocol `mcp`, limit 5 (anonymous) |
| Attempts | `web-fetch` refused as an unapproved destination; `fetch-router` selected: "live approved endpoint and compatible schema" |
| Selected provider | record `ag_stduarpp6zzg`, handle `fetch-router`, endpoint host `fetchrouter.dev` |
| Tool call | `fetch_page` with only the canonical official URL, `mode=markdown`, `max_cost=1` |
| Registry/tool requests | 17 recorded requests in the manifest, all HTTP 200/202, hosts `wellknown.network` and `fetchrouter.dev` only |

### SI 401/2023 (required match)

A plain direct fetch of the order print view returned bytes identical to
the archived HTML, and the cited Article 2 clause (37 words) was located in
the official text before any provider was consulted.

| SHA-256 input | Digest |
|---|---|
| Official Irish HTML, fresh and archived | `6aaa8e2954a089914d0ab7a5ec53f517c12489bfdc83a071f4059208fd150fdb` |
| Article 2 clause, identical normalized text from both sources | `4bcc843733d69233f7e94437c4e3d334ed6b05bb7bd43b950b27904813e3b272` |
| Returned Irish Markdown after the first receipt line | `ef435aa4984e8f1639c7629f412771b3c91062e53cffd588a3d2ecc99a3b9685` |

These are byte-for-byte the digests recorded in
[discovery](discovery.md) on 13 December 2026. `VerifyRelease` returned no
fallback, a selected provider, and 37 matched words.

### gov.ie press release (freshness and corroboration)

The pinned release was fetched directly over HTTP/1.1 with the Irish
source's browser user agent — the transport the monitor itself builds for
gov.ie — and answered HTTP 200. The text extracted from that fresh page was
trimmed to the opening announcement, and `VerifyRelease` was called with
the canonical release URL and that text.

| SHA-256 input | Digest |
|---|---|
| Fresh gov.ie page body | `642fe4e6bed4145e7ae4d3c2509269f1ff04f54a877f90ed9439d7a46951c04d` |
| Text extracted from the fresh page | `2318a576088e5482964ff6c69ba00358bd2c1d6f02fcd1a90284fc6c317b0de4` |
| Matched 32-word passage | `6478e5a6afb2bef717206ba2f400bb1a156de2eed53e1d0f65fc861c51ee36ba` |
| Returned release Markdown after the first receipt line | `2745317d851547aca5f218c6f3f6d7fe4a5c3fa848ddabde0904129916e450d4` |

Verdict: **matched**, 32 words, no fallback, `MatchedWords` and the
retrieved-page digest populated. This is the first live exercise of the
gov.ie branch of the `VerifyRelease` allowlist added for T9.9
(`^https://www.gov.ie/en/department-of-health/press-releases/[a-z0-9]+(?:-[a-z0-9]+)*/$`,
with the default 32-word windows for non-Irish-order URLs). Offline tests
cover the canonical shape end to end through a fake transport and refuse
near misses (plain http, another host, a missing trailing slash, an
uppercase slug, a query string, the bare index path, another department,
and an empty hyphen segment) before any transport call.

## Sponsor receipt: SubQ Savant (extraction blocked at review)

| Item | Value |
|---|---|
| Approved model | `subq-savant-1.4-free` |
| Preflight | listed, free and without training at 14:24 UTC (see above) |
| Stage 3a source | pinned historical release (`pinned-txt`), SHA-256 `5d87d184…ac3b2`, via the historical replay monitor; recorded, non-asserting |
| Stage 3b source | live official HTML (`live-official-html`), SHA-256 `642fe4e6…c04d`, via a historical-replay monitor fed the stage 2 bytes by a custom transport; asserting |
| Result | both attempts `needs_review` at the `review` stage, reason `independent review did not verify draft` |

For stage 3b the monitor returned one pending document for the pinned slug
whose archived digest is the HTML digest above, whose extracted-text digest
is `2318a576…0de4` (identical to the stage 2 freshness extraction), and
whose text contains the reviewed rule's expansion passage under
normalisation. The extraction client was then required to reach `reviewed`
together with the reviewed expression, effective date `2023-08-11` and the
HTML digest as the expansion source. It did not reach `reviewed`, so those
three asserts were not evaluated; the candidate policy digest and expansion
passage (in the manifest stage detail) are recorded instead. A later
successful run must still show them.

Live calls in the remediation run, at zero cost. Response IDs are the first
12 characters of the SHA-256 of the provider's ID. No prompt or reply is
recorded in the manifest or here.

Stage 3a (`pinned-txt`, historical):

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:24:29 | 1.1 | 2209 / 73 | `64f2012f5c7f` |
| Extraction (attempt 1) | 14:24:30 | 107.3 | 2498 / 12615 | `e3d3db4674ca` |
| Extraction (attempt 2, repair) | 14:26:18 | 131.8 | 2510 / 14780 | `380ab1ffb88b` |
| Review | 14:28:30 | 14.2 | 2608 / 1495 | `a2f6f3b732ee` |

Candidate recorded for stage 3a: policy SHA-256
`2092d68ef9f6b9d6074678dff80d8d6ec540740de314641952f115b446b67813`,
expansion passage SHA-256
`17b67fe3fb9a4ebfad43d80116f62f9ac20b8281c8ac9aa6c9c3ed1ccdde64a4`.
Outcome recorded as not selected, so the trace proceeded to stage 3b.

Stage 3b (`live-official-html`):

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:28:44 | 1.2 | 467 / 65 | `bf5d1ae366be` |
| Extraction (attempt 1) | 14:28:45 | 81.2 | 756 / 10926 | `da70f49ce29f` |
| Extraction (attempt 2, repair) | 14:30:06 | 90.8 | 768 / 9662 | `e3805a92ca12` |
| Review | 14:31:37 | 12.1 | 945 / 1022 | `9151629857a0` |

Candidate recorded for stage 3b: policy SHA-256
`b0f7d1a560fea2a019760876a6f8a89988ba0f26cde3a923bf7cb308223cf096`,
expansion passage SHA-256
`34ad3a9a188ee75b8dd8d66f11d0a68a2f0ad5e236f579342feed6ac6eb79d0b`.

Classification judged both sources relevant. In each attempt the first
draft did not pass the local checks in
[`internal/agent`](../internal/agent/extract.go) (verbatim passage in the
monitor text, baseline copied unchanged, expansion citation naming the
exact source digest and location, cited predicates, effective date), the
automatic repair attempt did pass them — a review call followed in both
attempts — and the independent review then did not verify either draft.

## Sandcovery via Keel: not reached

No sandbox receipt exists for this trace. Both extraction attempts were
refused before candidate commit, before the sandbox preflight count, and
before any provider call that allocates a sandbox, so there is no sandbox
lifecycle to record. The evaluator binary was built in-test and hashes to
`8d52f6f2c40ecd5d589034a755d3b43c63193a25cbc43064f28692e778a88821`
(the same digest as the [live workflow](live-workflow.md) build and as the
earlier runs of this trace), but it was never staged into a sandbox. A
future successful run must still show, in one trace: a fresh sandbox,
results digests equal between sandbox and the offline evaluator on identical
pinned inputs, per-case agreement with the Irish answer key (98 newly
eligible, 100 unchanged, 2 unclear, 0 losses), and provider-confirmed
destruction with none still running.

## In-product provenance: not reached

The live-workspace stages (workspace view over HTTP, a manual gov.ie source
check, approval freeze, impact apply, reviewed English draft) sit behind
extraction in the trace and were not exercised live. They remain covered
offline by the replay and httpapi test suites; no live claim is made here.
In particular, approval's check that the expansion passage appears verbatim
in the archived source bytes was not reached in either attempt, so this run
says nothing about passage-in-raw-HTML for a live-HTML candidate.

## Blockers

Exact failure of the remediation run (scrubbed; no prompt, reply or
credential material exists in the manifest). Stage 3a's identical
status/stage/reason are recorded in its manifest stage; the test stops on
the stage 3b line:

```text
live-ireland [extraction-live-html]: status "needs_review" stage "review" reason "independent review did not verify draft"
```

What this run establishes, and what it does not:

- Stage 2 freshness and both Wellknown matches are unchanged and clean
  (digests above, identical to the earlier runs).
- The stage 3b monitor text is exactly the stage 2 extracted text
  (identical extracted-text digest), so the live-HTML source reached the
  model as intended, with the HTML digest as its source.
- Neither attempt failed the local citation check on its repair draft:
  both reached the independent review call. The pinned-txt line-break
  defect therefore did not deterministically block stage 3a in this run
  either — its repair draft cited a short passage and passed the local
  checks, unlike the two earlier complete runs, which stopped at
  `invalid citation`. Live-HTML extraction likewise passed the local
  checks. The refusal in this run is the independent model review
  (`VERIFIED` was not returned for either draft), in production code that
  this remediation does not change.
- The manifest deliberately holds no prompt, reply or draft expression, so
  this run does not establish why the reviewer rejected either draft.
  Diagnosing that — and any prompt or review change it might call for — is
  production extraction work beyond T9.9's scope (the only production
  change in this branch remains the gov.ie allowlist); it needs its own
  reviewed change, not a weaker assert.

What remains to close
[T9.9](https://github.com/nrynss/ripple/issues/71): a live extraction that
passes the existing checks, is verified by the independent review, and
matches the reviewed Irish expression and effective date, followed in the
same trace by candidate commit from the extraction bytes, the Sandcovery
run, approval, impact apply, reviewed draft and live workspace view
described above. Until then this document is the blocker record and the
Wellknown receipt; the issue stays open.

## Repeat it

Skipped by default; offline `go test ./...` never calls a provider. Check
[readiness](credentials.md#check-readiness) first and stop if the model is
no longer free or may train on requests. Wellknown search and FetchRouter
are anonymous, so no Wellknown key is passed. A successful run creates one
billable sandbox; the runs recorded here created none.

```sh
python3 scripts/credentials.py preflight --probe
```

```sh
RIPPLE_LIVE_IRELAND=1 RIPPLE_LIVE_IRELAND_OUT=/tmp/opencode/live-ireland-manifest.json \
  python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
  go test -run TestLiveIreland ./tests/e2e -v -count=1 -timeout 30m
```

`RIPPLE_LIVE_IRELAND_OUT` receives the scrubbed manifest (mode 0600) behind
this record: per-stage digests, both extraction attempts with their
provenance labels, Wellknown attempts and digests, hashed model response
IDs with token counts, and — on a successful run — the short sandbox ID,
provider lifecycle fields and cleanup state. It holds no keys, prompts,
replies, case dates of birth, or full sandbox IDs.
