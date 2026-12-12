# Ripple implementation

[Project overview and delivery checklist](../README.md)

## Runtime and code boundaries

Use Go 1.27.1 or compatible newer Go throughout the service, monitor, MCP server and evaluator. Embed the Svelte 5, TypeScript and Chaaya frontend in the service. Pin [Keel v0.10.0](https://github.com/nrynss/keel/tree/v0.10.0) and [@nrynss/chaaya 0.7.0](https://www.npmjs.com/package/@nrynss/chaaya/v/0.7.0).

| Path | Responsibility |
|---|---|
| `cmd/ripple` | Serve the embedded UI, HTTP routes, SSE, MCP and the polling worker |
| `cmd/ripple-eval` | Standalone CLI for validate, test and compare, with JSON files in and out |
| `internal/monitor` | Source adapters, scheduling, archived replay and deduplication |
| `internal/agent` | SubQ Savant client, review prompts, schema checks and outreach templates |
| `internal/policy` | Typed rule tree, validation, deterministic evaluation, trace and structural diff |
| `internal/history` | DoltLite commits, branches, review and activation |
| `internal/impact` | Keel workload specification, run manifests, results validation, historical decisions and holds |
| `internal/discovery` | Wellknown search, capability inspection and approved tool invocation |
| `web/src` | Inbox, review, impact, history and outreach views |

Use Keel's sqlite, job, stream, wire, gate and throttle packages. Chaaya's Keel adapter handles errors, job progress and reconnects. Keep the evaluator independent of Keel, databases, network clients, clocks and model credentials. It must reproduce a run offline.

## From document to candidate

Poll configured official listings using source-specific Go adapters. Use conditional HTTP reads where supported and allow manual refresh. Keep the original document under its SHA-256. Compare canonical URLs, document IDs and extracted text hashes. Ignore portal decoration changes, archive irrelevant documents and preserve both copies when a notification is replaced. Route extraction failures to review. Replay injects an archived response and controlled clock at this same adapter boundary.

Call `subq-savant-1.4-free` through [OpenCode Go](https://opencode.ai/docs/go/) over HTTP. The OpenCode selection is `opencode-go/subq-savant-1.4-free`. It accepts up to 4 million tokens of context and is free during a limited promotion. Move to the paid version when it becomes available. Requests are not used for training, but the provider retains them and may review them for misuse. Send only public documents, field definitions, synthetic fixtures and generic templates. Keep all household data and individual decisions out of prompts.

Classify relevant changes, extract the amended tree, review it against the document in a separate call, propose tests and draft templates. Bound repair attempts. Validate JSON types, allowed fields, operators, tree depth and literal citations locally. A failed review leaves a visible draft. Model cost scales with amendments, independently of household count.

## Rule contract

Each clause keeps its ID, verbatim passage, source hash and location. A rule version binds the clauses, expression, effective interval and input schema. The model produces data only. The Go evaluator interprets a closed set of operations. Start with all, any, not, typed comparisons, membership, presence and dates. Compute age on an explicit evaluation date.

A simplified expansion over an established prior result looks like this.

```json
{
  "op": "any",
  "children": [
    {"op": "eq", "field": "previously_eligible", "value": true, "clause_id": "baseline"},
    {"op": "gte", "field": "age_on_date", "value": 70, "clause_id": "expansion"}
  ]
}
```

Resolve each clause ID against the evidence registry. Reject unknown operations. Missing facts produce unknown. True dominates OR, false dominates AND, and NOT preserves unknown. Return the verdict, matched and failed clauses, missing fields and a step trace. Use the same caseload and evaluation date for both versions to isolate the rule change.

| Old | New | Group |
|---|---|---|
| Ineligible | Eligible | Newly eligible |
| Eligible | Ineligible | Losing eligibility |
| Same known verdict | Same known verdict | Unchanged |
| Either verdict unknown | Any comparison involving unknown | Unclear |

Re-evaluate every household. An added clause can affect people with no dependency on it. Flag superseded reasoning for review, retain original decisions and explain each hold. Suppress outreach until holds clear.

## Storage and approval

- **policy.doltlite** holds schemes, document references, clauses, expressions, generated fixtures and review evidence. Use the [Go driver](https://github.com/dolthub/doltlite-driver) through database/sql. It requires cgo and zlib. Build the service accordingly. Serialize branch writes and isolate reads of the approved version from candidate checkouts.
- **operations.sqlite** holds monitor settings, jobs, cases, runs, evaluations, decisions, holds, approval events and outreach. Keep household records out of version history.
- **documents/** holds immutable source bytes. Record published, discovered and effective dates separately.

Branch from the approved head into `candidate/<scheme>/<date>-<hash>`. Commit source evidence, typed rules and fixtures. Bind the preview to base and candidate commits, evaluator hash, dataset hash and date. Record test output separately to avoid changing the reviewed commit. Require fresh validation after any change.

Only authenticated human actions can approve an amendment or draft. Reject approval against a moved base. Merge the reviewed content and record the resulting commit. Keep a separate active-version pointer for future-effective amendments. Persist an activation intent and reconcile it on restart before advancing the pointer. A crash between database writes must never activate an unapproved policy or duplicate an outreach draft.

## Keel contribution

Keep the reusable execution code in [Keel](https://github.com/nrynss/keel). Ripple consumes the packages directly. There is no separate SDK repository or private copy of the provider client. All three issues below shipped in Keel v0.10.0. The [example](https://github.com/nrynss/keel/blob/v0.10.0/sandbox/example_test.go) uses a fake provider. Verify the live integration separately.

| Issue | Ownership and acceptance |
|---|---|
| [#111](https://github.com/nrynss/keel/issues/111) | `github.com/nrynss/keel/sandbox` owns one bounded run. Validate inputs before allocation, stage files, execute with arguments, stream progress, collect declared artifacts and report cleanup separately from workload failure. Test with a fake provider. |
| [#112](https://github.com/nrynss/keel/issues/112) | `github.com/nrynss/keel/sandbox/sandcovery` implements that contract using net/http against the [REST API](https://www.sandcovery.com/docs/api) and [OpenAPI document](https://www.sandcovery.com/openapi.json). Inject credentials and transport. Test transfers, streams, errors and inspection by ID with httptest. |
| [#113](https://github.com/nrynss/keel/issues/113) | A generic file-processing example demonstrates the provider alone and integration with existing Keel packages. The offline path uses a fake and verifies output and cleanup. Explain how to opt into a billable live run. |

Keep the Keel packages independent of case records, policy formats, database drivers and UI details. The provider needs no application framework. Combine private artifacts in mediastore, gated requests and cost reservations when a reliable upper bound is available. Track provider units separately from model usage and distinguish estimates from confirmed charges.

## Sandcovery run

Ripple's impact service supplies the evaluator, files, arguments, limits and expected output to Keel. Publish sanitized lifecycle events through job and stream for Chaaya. Keep raw logs private. Persist the sandbox ID in operations.sqlite immediately after creation so a restarted service can reconcile outstanding resources.

Use `sandcovery.New` and `sandbox.NewRunner`. Persist allocation in `Config.OnID`. Filter `OnOutput` before forwarding progress. Use `ServeTopicSnapshot` for reconnectable named events and a bounded `maxEvents` history in Chaaya. Fetch one authoritative snapshot per open and apply only newer revisions.

1. Create a fresh sandbox for each validation or approved run. Sponsored hours exclude snapshots and personal provider keys. Set expiry and arrange cleanup even after cancellation.
2. Upload a matching Linux build of `ripple-eval` with CGO_ENABLED=0, both policy JSON files, fixtures and synthetic cases. Set the evaluator’s executable flag. Verify hashes and check the binary against the default 8 MiB per-input limit. Set an explicit bounded MaxInputBytes if needed. Keep credentials on the host.
3. Use one sandbox.Request with Argv invoking `./ripple-eval run`. That command validates both policies, runs tests and compares cases only if validation passes. Keel collects declared artifacts only on exit zero. Report completed policy checks in a structured verdict file, block approval on any failed check and reserve nonzero exits for execution failures. Include independent boundary tests, generated cases, historical replay and properties specific to this amendment. An expansion alone must preserve every prior positive result. Surface counterexamples.
4. Fetch results and logs, check exit status, case coverage, uniqueness, verdict values and citations. Store the sandbox ID, input and executable hashes, timestamps, test results and output digest. Keel attempts destruction with an independent bounded context, including on cancellation. Check Result.CleanupErr separately. Use Runner.Inspect and Runner.Destroy to reconcile known IDs.

On an ambiguous create or execute response, never blindly replay the operation. Inspect known IDs and reconcile unfinished runs before resubmission. Surface uncertain outcomes to the operator.

Preview only on synthetic fixtures before approval. The approved run uses the same artifact hashes and fresh input manifest. Fail closed on missing results.

## Discovery and assistant access

Use [Wellknown](https://wellknown.network/docs) to discover document retrieval and translation tools. Inspect actual capability, availability and trust before calling one. Show the selected provider or failure. Use direct official retrieval and a clearly marked manual translation queue if discovery fails. Translate templates with placeholders, validate every placeholder and fill values locally.

Expose list_monitored_schemes, check_for_updates, list_pending_amendments, get_amendment_diff, get_impact_preview, explain_case, list_stale_decisions, draft_outreach and get_policy_history over MCP. Scope access by caseworker. Rate-limit refresh and drafting. Keep approval and sending out of MCP.

## Integration checks

- [ ] Open both databases in one service build, branch, diff, merge, reopen and recover a stopped activation. Confirm the evaluator builds separately without cgo.
- [ ] Exercise cancellation during transfer and execution, failed destruction and restart recovery. Check for duplicate execution, leaked resources and sensitive event payloads.
- [ ] Run the evaluator in a fresh sandbox, retrieve its JSON and verify destruction. Repeat offline and compare verdicts.
- [ ] Test SubQ Savant on nested exceptions, missing dates and unsupported clauses. Verify no household data reaches external services.
- [ ] Test ages 69 and 70, a prior eligible person with missing age, and a missing age without prior coverage. The [PM-JAY expansion](https://www.pib.gov.in/PressReleaseIframePage.aspx?PRID=2116209&lang=2&reg=48) supplements the [earlier criteria](https://www.pib.gov.in/PressReleasePage.aspx?PRID=1576128&lang=2&reg=48). Do not model the baseline as a single income threshold.
- [ ] For the optional [APY amendment](https://egazette.gov.in/WriteReadData/2022/238023.pdf#page=2), distinguish new applicants from pre-October 2022 subscribers. Test both sides of the cutoff.
- [ ] Replay twice without duplicate work. Test unavailable tools, a changed candidate, rejected approval, delayed activation and missing sandbox results.
