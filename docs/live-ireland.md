# Live Ireland trace, 13 December 2026 — blocked at extraction

Recorded for [T9.9](https://github.com/nrynss/ripple/issues/71). The gated
live trace in [`tests/e2e/live_ireland_test.go`](../tests/e2e/live_ireland_test.go)
proves the Wellknown sponsor live, today, against two official Irish sources.
It then stops: the live model did not produce a citable draft of the pinned
Irish release, so the candidate was never committed, no sandbox was created,
and the approval, sandbox, draft and in-product stages were not reached.
[T9.9](https://github.com/nrynss/ripple/issues/71) therefore stays open on
those bullets. Nothing below substitutes a fixture for a live call.

Provenance stays distinct throughout:

- The amendment source for extraction is the **pinned historical release**
  text, SHA-256
  `5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2`,
  read through the historical replay monitor, exactly as in the offline
  replay. It is labelled historical everywhere.
- The Wellknown discovery, the official-source freshness fetches and the
  FetchRouter tool calls are **live and current**.
- The model calls are **live and current**, at zero cost. No sandbox was
  created by these runs, so there is no Sandcovery receipt to record.

The [preflight](credentials.md#check-readiness) at 14:05 UTC, before the
first attempt, found `subq-savant-1.4-free` listed, free and without
training (paid allowance used: rolling 0%, weekly 0%, monthly 61%), the
Sandcovery key accepted, and anonymous Wellknown search answering HTTP 200.
Both owner confirmations in [confirmations.json](../deploy/confirmations.json)
are dated 2026-12-12. Preflight exited 1 only because `RIPPLE_HOST` is not
set, which this trace does not use.

Two complete gated runs (manifests stamped 14:05:52 UTC and 14:11:03 UTC)
failed at the same stage with the same message. The Wellknown digests below
are identical in both runs, and are from the second run's manifest, which
overwrote the first at the path in [Repeat it](#repeat-it). A third,
diagnostic-only run inspected a single model reply locally; it is described
under [Blockers](#blockers) and is not part of the recorded manifest.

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
| Preflight | listed, free and without training at 14:05 UTC (see above) |
| Source | pinned historical release, SHA-256 `5d87d184…ac3b2`, via the historical replay monitor |
| Result | `needs_review` at the extraction stage, reason `invalid citation` — in both complete runs |

Live calls in the recorded (second) run, at zero cost. Response IDs are the
first 12 characters of the SHA-256 of the provider's ID. No prompt or reply
is recorded in the manifest or here.

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 14:11:24 | 2.1 | 2209 / 78 | `2db15b9cc868` |
| Extraction (attempt 1) | 14:11:26 | 69.3 | 2498 / 8013 | `f034593a7dca` |
| Extraction (attempt 2, repair) | 14:12:35 | 142.9 | 2510 / 15540 | `0a14123056b8` |

Classification judged the release relevant. Both drafting attempts were
refused by the same local checks that the offline replay passes, principally
the exact-citation check in
[`internal/agent`](../internal/agent/extract.go): a draft is only
`reviewed` when its expansion passage is a verbatim substring of the release
text, its baseline evidence is copied unchanged, and its expansion citation
names the exact source digest and location. The trace asserts the stronger
end state as well — expression and effective date deep-equal to the reviewed
[Irish rule](../schemes/ireland/new-policy.json), with expansion evidence
citing the pinned digest — and does not weaken those asserts to pass.

## Sandcovery via Keel: not reached

No sandbox receipt exists for this trace. The run stopped before candidate
commit, before the sandbox preflight count, and before any provider call
that allocates a sandbox. The evaluator binary was built in-test and hashes
to
`8d52f6f2c40ecd5d589034a755d3b43c63193a25cbc43064f28692e778a88821`
(the same digest as the [live workflow](live-workflow.md) build), but it was
never staged into a sandbox. A future successful run must still show, in
one trace: a fresh sandbox, results digests equal between sandbox and the
offline evaluator on identical pinned inputs, per-case agreement with the
Irish answer key (98 newly eligible, 100 unchanged, 2 unclear, 0 losses),
and provider-confirmed destruction with none still running.

## In-product provenance: not reached

The live-workspace stages (workspace view over HTTP, a manual gov.ie source
check, approval freeze, impact apply, reviewed English draft) sit behind
extraction in the trace and were not exercised live. They remain covered
offline by the replay and httpapi test suites; no live claim is made here.

## Blockers

Exact failure, identical in both complete runs (scrubbed; no prompt, reply
or credential material exists in the manifest):

```text
live-ireland [extraction]: status "needs_review" stage "extraction" reason "invalid citation"
```

A diagnostic run with the same gate and asserts, stopping after the first
drafting reply, confirmed the harness inputs are correct: the exact pinned
source digest, the recorded location (canonical release URL plus " — opening
announcement, first body paragraph"), and the baseline evidence all reached
the model unchanged, and the sanitising recorder found nothing private in
any prompt. The model instead drafted an expansion citing the release's
Notes paragraph on the GP Agreement, structured as an age-6-to-8 rule rather
than the reviewed single under-8 rule; the local checks refused it, and the
automatic repair attempt then failed the citation check outright. In other
words, with the current prompt and this PDF-extracted historical text, the
model does not reliably produce the verbatim, exactly-shaped draft that the
offline replay fixture already satisfies. Fixing that is production
extraction work beyond T9.9's scope (the only production change here is the
gov.ie allowlist); it needs its own reviewed change, not a weaker assert.

What remains to close
[T9.9](https://github.com/nrynss/ripple/issues/71): a live extraction that
passes the existing checks and deep-equals the reviewed Irish rule, followed
in the same trace by the Sandcovery run, approval, impact apply, reviewed
draft and live workspace view described above. Until then this document is
the blocker record and the Wellknown receipt; the issue stays open.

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
this record: per-stage digests, Wellknown attempts and digests, hashed model
response IDs with token counts, and — on a successful run — the short
sandbox ID, provider lifecycle fields and cleanup state. It holds no keys,
prompts, replies, case dates of birth, or full sandbox IDs.
