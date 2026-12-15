# Ripple

**One shared engine, many welfare schemes.** When a welfare rule changes, which decisions need another look? Ripple compares a cited amendment with the previous rule across a synthetic caseload and leaves approval with the caseworker. The same build switches between Ireland and India. A third scheme runs through the same engine in tests.

[Watch the captioned walkthrough](docs/demo/walkthrough.mp4) · [Read the transcript](docs/demo/transcript.md) · [View the slides](docs/demo/Ripple.pdf) · [Run the demo](docs/demo.md) · [Architecture](docs/architecture.md)

> The [2 minute 20 second walkthrough](docs/submission.md#video-chapters) shows a local packaged replay with synthetic cases and scripted reviewer actions. Dated evidence cards show separate live provider runs. The final shot checks the public deployment’s health.

[![Ripple title card for the captioned Ireland and India walkthrough](docs/demo/cover.png)](docs/demo.md)

## Add a scheme: bundle + adapter, engine unchanged

The evaluator reads a data bundle containing the manifest, baseline policy, pinned tests, synthetic cases, evidence and outreach templates. Workspace replay also requires a small Go adapter for the source, recording and drafting instructions. A new publisher format needs a new monitor source. Shipping a scheme in the browser also requires registration, fixtures and scheme-specific labels. See the [scheme guide](docs/schemes.md) and [onboarding steps](docs/onboarding-scheme.md).

The fictional ferry test reuses the PIB source with its own adapter. HTTP replay, approval and standalone evaluation pass with **no changes to shared engine, route, frontend or provider code**. The ferry is test-only. Its staged evaluator output is `results.json` SHA-256 `cacd9bdae0d2cec62daed44bc2ed6f466347483bf7a7087c7e3531aa29cbc9ac`. One standalone evaluator binary passes all three bundles (PM-JAY `ce477416…364b`, Ireland `38c70d36…da7c`, ferry `cacd9bda…bc9ac`; full digests in [onboarding-scheme.md](docs/onboarding-scheme.md#what-this-change-touched-issue-70)):

```sh
go test -run TestExtensibility ./tests/e2e -v
go test ./internal/evalrun ./internal/scheme
go test -run TestBothCountriesSameEvaluatorBinary ./tests/e2e -v
```

![Ripple header with a closed scheme selector showing the IE label, jurisdiction, scheme name and 11 August 2023 date, with Historical replay and Synthetic data chips](docs/demo/stills/ie-selector.png)

## One build, two countries

The stills show a local packaged replay. A [private Hetzner check](docs/drill-evidence.md#private-hetzner-staging-check) separately verified both schemes in one deployed container. The [hosted replay](docs/hosting.md#current-release) runs the same build and switches between both schemes.

Switching the header selector moves the whole workspace — jurisdiction, name, evaluation date and mode — between the registered schemes (`pmjay`, IN, 2024-10-29; `ireland`, IE, 2023-08-11). State is retained per scheme, only the active scheme polls its source, and every request and MCP result is bound to the active scheme. Both stories below use synthetic cases only; counts describe the invented cases, never measured public impact. This prototype cannot determine actual entitlement.

### Ireland: under-6s become under-8s

Ireland's expansion (in force 11 August 2023) is replayed from the pinned Department of Health release and S.I. 401/2023 evidence ([source notes](docs/sources-ireland.md)).

| Outcome | Synthetic children | What the reviewer sees |
|---|---:|---|
| Newly eligible | 98 | Children aged 6 or 7 gain cover; guidance says whether the family must register or the existing card is extended automatically. |
| Unchanged | 100 | Includes the 8th-birthday boundary. |
| Unclear | 2 | A consulted fact is missing; no guess is offered. |
| Losing eligibility | 0 | The expansion preserves prior positive decisions. |

![SYN-IE-028 case detail: a child aged 8 on 11 August 2023 is unchanged because the under-8 change does not apply, with Follow-up: No follow-up needed](docs/demo/stills/ie-syn-ie-028.png)

- `SYN-IE-028` turns 8 on the evaluation date: **unchanged**, “this under-8s change does not apply”. The boundary is cited, not rounded.
- `SYN-IE-034` has no date of birth and no other route: **unclear**. The guidance panel says registration guidance is unclear and a caseworker should confirm the facts.

![SYN-IE-034 case detail: a synthetic household with no date of birth is unclear, registration guidance is unclear and a caseworker should confirm the facts, with Follow-up: Follow-up unclear](docs/demo/stills/ie-syn-ie-034.png)

### India: PM-JAY senior expansion

India's [29 October 2024 announcement](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3) expanded AB PM-JAY coverage to people aged 70 and older. The replay applies the new age test on the launch date ([source notes](docs/sources.md)).

| Outcome | Synthetic households | What the caseworker sees |
|---|---:|---|
| Newly eligible | 50 | SYN-003 turns 70 that day. Its previous decision needs review. |
| Losing eligibility | 0 | The expansion preserves all prior positive decisions. |
| Unchanged | 149 | SYN-006 keeps prior coverage despite a missing birth date. |
| Unclear | 1 | SYN-005 has neither a birth date nor prior coverage. A person must check the missing fact. |

All 200 outcomes in each scheme match an [independent answer key](testdata/cases/answers.json) (Ireland: [its own key](testdata/cases/ireland/answers.json)).

![SYN-003 case detail: a synthetic household newly eligible at age 70 on 29 October 2024, with the earlier rule ineligible and the expansion eligible](docs/demo/stills/pmjay-syn-003.png)

A reviewer approves the exact previewed version, clears the SYN-003 hold with a reason (“Verified the birthday against the cited age test”), and separately approves the Malayalam draft. In the replay that draft uses the reviewed template with a simulated translation — labelled replay-simulated, filled with the case ID locally, approve-only: **Ripple sends nothing**.

## Evidence, labelled by provenance

Live, historical, simulated and fallback evidence are kept separate everywhere ([architecture](docs/architecture.md#provenance-labels)). Sanitised receipts:

- **Wellknown (live, Ireland)** — actual invocation, not directory discovery alone: FetchRouter matched all 37 words of the S.I. 401/2023 Article 2 clause and a 32-word gov.ie release passage against fresh official fetches on 13 December 2026 ([discovery](docs/discovery.md), [live Ireland](docs/live-ireland.md)). Digests include clause `4bcc8437…3b272`, official HTML `6aaa8e29…150fdb`, gov.ie matched passage `6478e5a6…ba`.
- **Ireland extraction** — The archived text yielded no verified candidate. Earlier independent reviews returned `REJECT`, and some attempts to generate a draft from HTML returned `UNSUPPORTED`. In the [successful live trace](docs/live-ireland.md), SubQ Savant extracted a candidate from fresh gov.ie HTML and independently returned `VERIFIED`. Sandcovery matched the offline evaluator and the answer key (sandbox `sbx_…7b9883`, destroyed, results digest `3d4fadf1…35f3`). A simulated reviewer activated the amendment. The interactive replay uses pinned historical evidence and recorded providers.
- **India extraction + sandbox (live, #59)** — from the pinned PIB excerpt, the live model drafted and reviewed the candidate (`410ab406…e6`), two Sandcovery runs matched the offline result 50/149/1 (results `68b68c5a…511a`; sandboxes `sbx_…707d8f`, `sbx_…14fa26`, both destroyed), and Faceabot produced the Malayalam draft (locally filled, approved in the trace by the simulated reviewer) ([live workflow](docs/live-workflow.md)).
- **MCP (scoped)** — nine tools; a reviewer’s assistant can inspect evidence and request a draft but cannot approve, clear a hold or send. On the local replay instance used for the stills, `explain_case` for SYN-003 returned the envelope `{"mode":"replay","scheme":"pmjay","result":…}` ([recorded values](docs/architecture.md#recorded-mcp-envelope-local-replay-stills-13-december-2026)).

A fallback is labelled where it occurs: PIB corroboration uses `direct_official_retrieval` when the provider returns no match, and replay providers are fixtures, never silent substitutes for the live receipts above.

## Try it

[Open the hosted replay](https://ripple.nryn.dev/) with a reviewer login or [check its public health](https://ripple.nryn.dev/health). See the [deployment checks](docs/hosting.md) for the release and access details.

[Start the authenticated workspace](docs/demo.md#start-the-workspace) to inspect a diff, run the preview, approve the exact version and clear a hold with a reason. The Malayalam draft needs separate approval. Ripple has no send operation.

For a headless check from the repository root, use Linux amd64, Go 1.27.1 or newer, a C compiler and zlib development headers. The initial build needs access to Go modules.

```sh
./scripts/smoke.sh
```

The [smoke suite](tests/e2e) runs the replay twice, checks the UI and assistant against the same decisions, tests interrupted work and rejects a changed candidate. It prints a JSON manifest with hashes and totals. No provider keys are needed.

## How it works

1. Per-source monitor adapters (PIB, gov.ie) archive the official excerpt. The [extraction client](internal/agent) proposes and independently reviews a rule; Ripple checks citations against the archive and stores the proposal on a DoltLite branch.
2. The [Go evaluator](docs/evaluator.md) validates a closed set of expressions and compares both versions on the same date. Keel manages the workload; in live traces the same evaluator runs in a Sandcovery sandbox and must match the offline result.
3. The Svelte workspace follows progress through Chaaya. A reviewer approves a particular preview and candidate; affected cases go on hold; each clearance is recorded separately.
4. A translator sees only a generic template; Ripple fills the case identifier locally. Approval and hold clearance remain human actions.

The [architecture](docs/architecture.md) diagram (with a text description), the [integration and release checklist](docs/submission.md), the [implementation plan](docs/implementation.md), the [deployment guide](docs/operations.md) and [packaging checks](.github/workflows/verify.yml) complete the picture. Dependency licences are inventoried in [submission.md](docs/submission.md#contribution-and-licence-inventory).

## Development

Use the [task index](docs/tasks.md) and [live board for project members](https://github.com/users/nrynss/projects/2/views/1). Check prerequisites, claim a Ready issue and mark it In progress. Link the PR, test the acceptance criteria and obtain independent review. Commit fixes and review again until clean. After merge, close the issue, update the board and check newly unblocked tasks. Load credentials through the [keyring helper](docs/credentials.md). Keep them and private records out of source control and tests.

## Licence

Ripple is licensed under the [Apache License 2.0](LICENSE). Dependencies, fonts and icons keep their own licences, listed in the [licence inventory](docs/submission.md#contribution-and-licence-inventory). The archived government excerpts under `testdata/` remain the publishers' text and are included as cited evidence. All cases are synthetic.
