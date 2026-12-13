# Live Ireland trace, 13 December 2026 — blocked at extraction

Recorded for [T9.9](https://github.com/nrynss/ripple/issues/71). The gated
live trace in [`tests/e2e/live_ireland_test.go`](../tests/e2e/live_ireland_test.go)
proves the Wellknown sponsor live, today, against two official Irish sources.
It then stops at extraction. In the iteration-2 run recorded below, stage 3a
(pinned text, one attempt) and stage 3b attempt 1 (live HTML) each produced a
draft that passed the local citation checks and was then refused by the
independent model review — the captured review reply in both cases is the
single token `REJECT`. Stage 3b attempts 2 and 3, each a fresh `Extract` call
on the identical live-HTML monitor text, stopped earlier: the generation
reply was `UNSUPPORTED`, so no draft and no review call followed. No reviewed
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
  It is labelled historical everywhere. It was attempted exactly once.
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

The iteration-2 [preflight](credentials.md#check-readiness) at 14:42 UTC,
before the recorded run, found `subq-savant-1.4-free` listed, free and without
training (paid allowance used: rolling 0%, weekly 0%, monthly 61%), the
Sandcovery key accepted, and anonymous Wellknown search answering HTTP 200.
Both owner confirmations in [confirmations.json](../deploy/confirmations.json)
are dated 2026-12-12. Preflight exited 1 only because `RIPPLE_HOST` is not
set, which this trace does not use. That is unchanged from the 14:24 UTC
preflight recorded in the previous version of this document.

One complete gated iteration-2 run (manifest stamped 14:45:56 UTC) recorded
one stage 3a attempt and three stage 3b attempts, and stopped at the stage 3b
extraction gate, per the trace design: a stage 3b refusal on every attempt is
recorded and stops the trace without reaching downstream stages. The
Wellknown digests below are identical to the earlier runs recorded in the
previous version of this document (manifests stamped 14:05:52 UTC,
14:11:03 UTC and 14:24:13 UTC), which failed at extraction with reason
`invalid citation` on the pinned text alone or at the independent review.
This iteration added diagnostic reply capture and, for stage 3b only, a
bounded harness-level retry loop (test harness only; no production code
changed). The loop is disclosed stochastic behaviour of the live model:
up to three `Extract` calls are made on stage 3b, stopping at the first
reviewed candidate. Production `Extract` itself still makes at most one
review attempt per call; the retry loop adds no review inside a call and
changes no production prompt or code.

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

## Sponsor receipt: SubQ Savant (extraction blocked)

| Item | Value |
|---|---|
| Approved model | `subq-savant-1.4-free` |
| Preflight | listed, free and without training at 14:42 UTC (see above) |
| Stage 3a source | pinned historical release (`pinned-txt`), SHA-256 `5d87d184…ac3b2`, via the historical replay monitor; recorded, non-asserting, exactly one attempt |
| Stage 3b source | live official HTML (`live-official-html`), SHA-256 `642fe4e6…c04d`, via a historical-replay monitor fed the stage 2 bytes by a custom transport; asserting, up to three harness-level attempts, stopping at the first reviewed candidate |
| Retry disclosure | verification-harness loop only — production `Extract` makes at most one review attempt per call; each stage 3b attempt is one fresh `Extract` call (fresh session inside `Extract`) |
| Result | stage 3a and stage 3b attempt 1: `needs_review` at the `review` stage, reason `independent review did not verify draft`, captured review reply `REJECT` in both cases. Stage 3b attempts 2 and 3: `needs_review` at the `extraction` stage, reason `the release has a condition, conflict or missing date that a rule cannot hold`, generation reply `UNSUPPORTED`, no candidate and no review call |

For stage 3b the monitor returned one pending document for the pinned slug
whose archived digest is the HTML digest above, whose extracted-text digest
is `2318a576…0de4` (identical to the stage 2 freshness extraction), and
whose text contains the reviewed rule's expansion passage under
normalisation. The same monitor document was supplied to all three stage 3b
attempts. The extraction client was required to reach `reviewed` together
with the reviewed expression, effective date `2023-08-11` and the HTML
digest as the expansion source. No attempt reached `reviewed`, so those
three asserts were not evaluated; per-attempt candidate digests and captured
review replies (in the manifest `attempts` detail, and summarised below)
are recorded instead. A later successful run must still show them.

Live calls in the iteration-2 run, at zero cost. Response IDs are the first
12 characters of the SHA-256 of the provider's ID. Model reply text is
recorded only in the manifest (scrubbed of credentials and case
identifiers); here it is quoted, if at all, only as the short verdict token
shown in the outcome summary. No prompt is recorded anywhere.

Stage 3a (`pinned-txt`, historical), attempt 1 of 1:

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:46:16 | 2.9 | 2209 / 91 | `7a32d36bfeea` |
| Extraction | 14:46:19 | 116.4 | 2498 / 14135 | `299f237c142b` |
| Review | 14:48:15 | 39.2 | 2611 / 3802 | `275e05fc9815` |

Candidate recorded for stage 3a: policy SHA-256
`cfd7844c5924bc3d1226f601128439a4caa1543c40de20b07e817e4d305cc13b`,
expansion passage SHA-256
`17b67fe3fb9a4ebfad43d80116f62f9ac20b8281c8ac9aa6c9c3ed1ccdde64a4`
(the same short tail passage as the previous run). Review reply: `REJECT`,
SHA-256 of the reply text
`ec947170824a09f8b502f402ac3ef7eb02b6a4096b54a190836b79d5155e0ed2`.
Outcome recorded as not selected, so the trace proceeded to stage 3b. The
single extraction draft passed the local checks on its first generation
this run (no repair call was needed), unlike the 14:24 UTC run.

Stage 3b (`live-official-html`), attempt 1 of 3:

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:48:55 | 3.2 | 467 / 110 | `4bcf027d9f9d` |
| Extraction (attempt 1) | 14:48:58 | 39.6 | 756 / 1991 | `5cbc29c74f8d` |
| Extraction (attempt 2, repair) | 14:49:37 | 74.5 | 768 / 3314 | `a6c1069cfec2` |
| Review | 14:50:52 | 15.6 | 907 / 699 | `036dc611722c` |

Candidate recorded for stage 3b attempt 1: policy SHA-256
`bcccde8b10a472840593429617c1459b81879354004f45616134ed28b7828755`,
expansion passage SHA-256
`53361928de7543ab56da41d6c56fd83ef2588041ea2fb18a861a1d98064086d7`
(a full-sentence passage from the live text, recorded in the manifest
attempt detail). Review reply: `REJECT`, reply SHA-256
`ec947170…5e0ed2` as above. The first draft did not pass the local checks;
the repair draft did, so a review call followed.

Stage 3b attempt 2 of 3:

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:51:07 | 3.4 | 467 / 69 | `e6f1d6689bc6` |
| Extraction | 14:51:11 | 48.2 | 756 / 2475 | `c15b43f1e631` |

Generation reply: `UNSUPPORTED` (11 characters). No candidate was produced,
the local checks and review were not reached, and there is no review reply
for this attempt.

Stage 3b attempt 3 of 3:

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:51:59 | 2.3 | 467 / 55 | `a75ef7f0c12c` |
| Extraction | 14:52:01 | 36.9 | 756 / 3135 | `2369170a0eaa` |

Generation reply: `UNSUPPORTED` (11 characters). As attempt 2: no candidate,
no local checks, no review call, no review reply.

Classification judged every source relevant (all four `Extract` calls).
Where a draft was produced (stage 3a attempt 1, stage 3b attempt 1 repair),
it passed the local checks in
[`internal/agent`](../internal/agent/extract.go) (verbatim passage in the
monitor text, baseline copied unchanged, expansion citation naming the
exact source digest and location, cited predicates, effective date), a
review call followed, and the independent review returned `REJECT` in both
cases. That token is exactly what the production review prompt asks for
when it does not verify (`VERIFIED` is the only accepting reply), so the
captured reply contains no objection sentence beyond the verdict itself:
diagnostic capture confirms the refusal is the reviewer's verdict, but the
reviewer's underlying objection is in its reasoning, not in the reply text
production collects. Attempts 2 and 3 show the generation step itself is
also inconsistent on identical supplied text: attempt 1 generated a
locally-valid draft on a repair, attempts 2 and 3 returned `UNSUPPORTED`
on their first generation.

## Sandcovery via Keel: not reached

No sandbox receipt exists for this trace. Every extraction attempt was
refused before candidate commit, before the sandbox preflight count, and
before any provider call that allocates a sandbox, so no sandbox was
created in this run and there is no sandbox lifecycle to record. The
evaluator binary was built in-test and hashes to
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
in the archived source bytes was not reached in any attempt, so this run
says nothing about passage-in-raw-HTML for a live-HTML candidate.

## Blockers

Exact failure of the iteration-2 run (scrubbed; no prompt or credential
material exists in the manifest, and model replies appear only there).
Stage 3a's identical review refusal is recorded in its manifest stage; the
test stops on the stage 3b gate line:

```text
live-ireland [extraction-live-html]: all 3 attempts refused at extraction gate: attempt 1: status "needs_review" stage "review" reason "independent review did not verify draft" review_reply "REJECT" review_reply_sha256 ec947170824a09f8b502f402ac3ef7eb02b6a4096b54a190836b79d5155e0ed2 candidate_policy_sha256 bcccde8b10a472840593429617c1459b81879354004f45616134ed28b7828755; attempt 2: status "needs_review" stage "extraction" reason "the release has a condition, conflict or missing date that a rule cannot hold" review_reply "" review_reply_sha256  candidate_policy_sha256 ; attempt 3: status "needs_review" stage "extraction" reason "the release has a condition, conflict or missing date that a rule cannot hold" review_reply "" review_reply_sha256  candidate_policy_sha256 ;
```

What this run establishes, and what it does not:

- Stage 2 freshness and both Wellknown matches are unchanged and clean
  (digests above, identical to the earlier runs).
- The stage 3b monitor text supplied to all three attempts is exactly the
  stage 2 extracted text (identical extracted-text digest), so the
  live-HTML source reached the model as intended, with the HTML digest as
  its source.
- Diagnostic capture found no evidence that the recorder or transport
  mangled anything the reviewer or generator saw. The recorder forwards
  the original request body bytes unchanged and returns the provider's
  response bytes unchanged to the production client; the new capture only
  reads a parsed copy of each reply. The drafts that reached review
  parsed as the expected single JSON policy object, cited the supplied
  source digest and location, and passed the production local checks —
  including verbatim passage-in-text. The captured replies
  are the exact single-token verdicts the production prompts prescribe
  (`REJECT`, `UNSUPPORTED`, and `RELEVANT` at classification). No
  harness-only fix was therefore indicated or made beyond capture and the
  disclosed retry loop; the refusal is in production extraction behaviour
  (`internal/agent`), which this iteration does not change.
- Two distinct live-model behaviours are now recorded, not one: the
  independent review rejects locally-valid drafts with a bare `REJECT`
  (stage 3a attempt 1 and stage 3b attempt 1), and generation on identical
  input is inconsistent (stage 3b attempt 1 repaired to a valid draft;
  attempts 2 and 3 answered `UNSUPPORTED` immediately). The manifest
  holds the captured replies for both, but because the review prompt
  requires only `VERIFIED`/`REJECT`, this run still does not establish the
  reviewer's semantic objection to either rejected draft.
- Downstream stages were not reached and no sandbox was created: candidate
  commit, sandbox preflight/run and offline compare, stale-approval
  refusal and correct approval, impact apply and case review, the reviewed
  English draft, the live workspace provenance view and cleanup all remain
  unexercised live by this trace.

Suggested next production change (separate issue; not made here): make the
reviewer's objection diagnosable without weakening the gate — for example,
have production review return a bounded, scrubbed one-sentence reason
alongside `REJECT` and store it in the extraction result, then investigate
with a fresh captured run why the reviewer rejects drafts that pass every
local check (and why generation returns `UNSUPPORTED` on identical input
intermittently). Any prompt or review change needs its own reviewed
production change; the harness retry loop must not be mistaken for a
production retry, and no assert here should be weakened to pass a rejected
draft.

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
are anonymous, so no Wellknown key is passed. A repeat is a new live run:
the harness again makes one stage 3a attempt and up to three disclosed
stage 3b attempts (the iteration-2 run recorded here used 1 + 3). A
successful run creates one billable sandbox; the runs recorded here created
none.

```sh
python3 scripts/credentials.py preflight --probe
```

```sh
RIPPLE_LIVE_IRELAND=1 RIPPLE_LIVE_IRELAND_OUT=/tmp/opencode/live-ireland-manifest.json \
  python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
  go test -run TestLiveIreland ./tests/e2e -v -count=1 -timeout 30m
```

`RIPPLE_LIVE_IRELAND_OUT` receives the scrubbed manifest (mode 0600) behind
this record: per-stage digests, both extraction stages with per-attempt
status/stage/reason, candidate digests and captured review replies (reply
text and its SHA-256) in the manifest only, Wellknown attempts and digests,
model response IDs with token counts and captured reply text per call, and
— on a successful run — the short sandbox ID, provider lifecycle fields
and cleanup state. It holds no keys or prompts, no case dates of birth, and
no full sandbox IDs; model replies are scrubbed of credentials and case
identifiers before storage and are never quoted in this document beyond
the short verdict tokens above.
