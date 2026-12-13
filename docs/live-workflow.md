# Live provider workflow, 13 December 2026

Recorded for [T8.8](https://github.com/nrynss/ripple/issues/59). One trace ran
the integrated service against all 200 synthetic cases with live providers:
the model drafted the amendment, two [Sandcovery](sandbox-evidence.md)
sandboxes evaluated it, a simulated reviewer approved and activated it,
and Faceabot translated the outreach draft. No fixture provider stood in for a live one.
Times are UTC. Sandbox IDs are shortened.

## Provenance stays distinct

- The amendment source is the **pinned historical excerpt** of the PIB
  release, SHA-256
  `c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826`,
  read through the historical replay monitor. Extraction from the full live
  release is refused by design (see [extraction](extraction.md)): it also
  states the Delhi and West Bengal exception and gives the age two ways.
- The model, sandbox and translation calls are **live and current**.
- Live PIB polling ran afterwards as a **separate track** in its own store.
  It never feeds the amendment.

The [preflight](credentials.md#check-readiness) at 12:50 UTC, before the
first attempt, and again at 12:54 UTC, before the recorded run, found
`subq-savant-1.4-free` listed, free and without training (paid allowance used:
rolling 0%, weekly 0%, monthly 61%), and the Sandcovery key accepted. Both
owner confirmations in [confirmations.json](../deploy/confirmations.json) are
dated 2026-12-12. Preflight exited 1 only because `RIPPLE_HOST` is not set,
which this trace does not use.

An earlier attempt minutes before the recorded run reached case review, then
failed on a missing drafts-table initialisation in the test itself. Both of
its sandboxes were destroyed; no provider was at fault. The trace below is
the complete rerun after that harness fix.

## Recorded run

| Stage | Provenance | Result |
|---|---|---|
| Extraction | historical source, live model | Reviewed draft; expression and effective date match the [fixture](../testdata/rules/new-policy.json) |
| Candidate commit | historical | Base `97f6b0ec3d141ba91e65bdd3a46fc290b6f88000`, candidate `7171adc2151d9ea0ff7d8f43ad31c9634d35af4d` |
| Sandbox preview | live sandbox | 50 newly eligible, 149 unchanged, one unclear, none losing eligibility |
| Repeat preview | live sandbox | Identical counts and identical results digest |
| Approval | live pins | Stale approval refused with the active pointer unchanged; correct approval active, merged commit is the candidate |
| Impact apply | live results | 200 cases, 51 initial holds |
| Translated draft | live translation | Malayalam (`ml`) from `faceabot-translate/translate_text`, case ID filled locally, then approved |
| Live polling | live listing, separate track | Listing read, outcome `ok` |
| Cleanup | live sandbox | Both runs verified and destroyed; none still running |

Commit IDs include the time, so they differ between runs.

### Extraction calls

Three live calls to `subq-savant-1.4-free`, at zero cost. Response IDs are
the first 12 characters of the SHA-256 of the provider's ID.

| Call | At (UTC) | Seconds | Tokens in / out | Response ID |
|---|---|---|---|---|
| Classification | 12:54:46 | 1.6 | 299 / 51 | `6ec50241a68a` |
| Extraction | 12:54:47 | 12.1 | 557 / 559 | `2cac391024f2` |
| Review | 12:54:59 | 33.0 | 624 / 1197 | `b98512ecd90c` |

The candidate policy (canonical committed bytes) hashes to
`410ab406dd6bae9b140871ecf4f2acc61f516e2888587ffb322926393ca6b8e6`.
The transport fails the test if a prompt holds the key, a case ID, or words
about households, decisions or reviewers that the release did not use.

### Sandbox previews and reconciliation

The test builds `ripple-eval` itself (CGO disabled, trimmed paths, no VCS
stamp) and pins it and every input. The old and new policies are the
canonical bytes committed in policy history.

| Staged file | SHA-256 |
|---|---|
| `ripple-eval` | `8d52f6f2c40ecd5d589034a755d3b43c63193a25cbc43064f28692e778a88821` |
| `scheme.json` | `b492e75897be8b99d0bf290128584e99ad277795adbc889219c72d3020560065` |
| `old-policy.json` | `d34cf89874f9681db31446677e4296a25dfe5550d9d2bda41fc519be73610ee1` |
| `new-policy.json` | `410ab406dd6bae9b140871ecf4f2acc61f516e2888587ffb322926393ca6b8e6` |
| `tests.json` | `54f4ca7329b24f222e2e7bea3891a164482e25ab6f83f771da0245c5c8d0ac35` |
| `cases.json` | `e3c73da415b4cf2842d64c7271ff4497c7dfaf621a0eb8a13faff1e44b711cc7` |

| Check | Run 1 | Run 2 |
|---|---|---|
| Results SHA-256 | `68b68c5a84a395d1d7931ece29e652bfec89d280ab86f9a4fac2402a8417511a` | same |
| Sandbox | `sbx_…707d8f`, created 12:55:33, destroyed 12:56:07 | `sbx_…14fa26`, created 12:56:09, destroyed 12:56:42 |
| Provider record | `destroyed`, end reason `destroyed` | `destroyed`, end reason `destroyed` |
| Local record | `verified`, cleanup `destroyed` | `verified`, cleanup `destroyed` |

Reconciliation joins every comparison change by case ID against the
independent key in [answers.json](../testdata/cases/answers.json)
(SHA-256 `2683c5ea9ccd89be93bf1970251d1e4ed4a3edbdae2146b8b180de192451052f`):
all 200 match — 50 newly eligible, 149 unchanged, one unclear, zero losing
eligibility. The test does not trust the counts alone.

### Approval, holds and draft

The test invoked `history.Activator` programmatically as a simulated human
reviewer. This trace did not exercise a browser session. Approval checked
the evaluator, dataset, scheme manifest and results digests above, mode
`live`, evaluation date 2024-10-29 and evidence quoted from the archive.

- A deliberately stale approval naming a non-existent run was refused
  (`ErrUnverified`, no matching verified manifest) and the active pointer did
  not move. This checks a tampered run ID only.
- The correct approval is `active`; the merged commit is the candidate.
- Impact apply recorded 200 cases with **51 initial holds**: the 50 newly
  eligible ("Previous exclusion requires review under the expansion") and
  the one unclear case ("Missing facts require a human decision").
  Explanation JSON hashes to
  `678ecf8f0e182c76b87a41a055f48fcef9324f3b2a9a61da3c1fce8d847b00f8` for a
  newly eligible case and
  `035ea9f3513f54494c316282c2b857904f5b7f225f3d111f7316643dfb949527` for the
  unclear case. The explanations themselves are not reproduced here.
- After clearing one newly eligible hold, the live translator returned a
  validated Malayalam template (SHA-256
  `e7f6666e08bcef38c6db9c1af3cb2ca07911f02eca8498b03a07bdbce1dc34a1`, the
  same text as the earlier [translation check](translation.md); it is not
  byte-identical to the scheme's reviewed Malayalam template). The draft
  fills the case ID locally, exactly once: draft digest
  `83d6618f82a6276a9c239ca96de33e00e843eae30fc419629a8c54ea02c44a76`.
  None of the four captured provider request bodies held a case ID or any
  case's date of birth; only the public English template crossed the
  boundary. Approving the draft left its text and digest unchanged.

### Live polling (separate track)

At 12:56:50 UTC a fresh live monitor read the PIB listing: outcome `ok`,
16 listed, 1 found (first release read under a `Releases: 1` bound),
15 remaining, none failed. The original manifest labelled the newest live
cursor digest (`fc88a576…`) as the listing hash. Reading a release also
writes a cursor, so the listing hash for that run is unverified. The test
now requires the digest for the exact live listing URL. The polling store
is separate from the historical amendment store.

### Cleanup

Both sandbox runs ended `verified` with cleanup `destroyed` locally, both
provider records show `destroyed`, and a final listing showed none running.
The test also destroys any sandbox it created if it fails midway.

## Repeat it

Skipped by default; offline `go test ./...` never calls a provider. Check
[readiness](credentials.md#check-readiness) first and stop if the model is
no longer free or may train on requests. This creates two billable
sandboxes.

```sh
python3 scripts/credentials.py preflight --probe
```

```sh
RIPPLE_LIVE_WORKFLOW=1 RIPPLE_LIVE_WORKFLOW_OUT=/tmp/opencode/live-workflow-manifest.json \
python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
  go test -run TestLiveWorkflow ./tests/e2e -v -count=1 -timeout 30m
```

`RIPPLE_LIVE_WORKFLOW_OUT` receives the scrubbed manifest (mode 0600) behind
this record: per-stage input/output digests, counts, short sandbox IDs and
provider call metadata. It holds no keys, prompts, replies, case data beyond
synthetic counts, or full sandbox IDs. Model replies vary between runs, so
the candidate policy digest and results digest can differ from the ones
above; the two sandbox runs within one trace must still agree. The results
digest also differs from the 12 December [Sandcovery
record](sandbox-evidence.md) because the evaluator now pins `scheme.json`
and the candidate's canonical committed bytes.
