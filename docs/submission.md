# Ripple · Agent Stack 48 review package

**Proposed entry** · Track 01, specialised agent · Human+Tech Week, Flourishing Cities & Communities and Human+AI Collaboration & Trust.

**Pitch** · One shared engine, many welfare schemes. A welfare help desk needs to know whose decisions changed after a new rule took effect. Ripple adds a scheme as bundle data files plus, only for a new source format, a small adapter — no engine change — then switches at runtime between Ireland and India in the same deployed build. It compares the full synthetic caseload, explains each difference with its citation and leaves approval with the caseworker. Ireland's under-8 GP expansion: 98 newly eligible need review, plus 2 unresolved (100 holds, including a missing date of birth); India's PM-JAY senior expansion: 50 newly eligible plus 1 unresolved need review (51 holds). Synthetic counts only — no measured public impact is claimed.

[Run locally](demo.md) · [Cover](demo/cover.png) · [Video](demo/walkthrough.mp4) · [Accessible transcript](demo/transcript.md) · [Slides](demo/Ripple.pdf) · [Editable deck](demo/Ripple.pptx)

## Track 01

| Stage | Demonstration | Evidence |
|---|---|---|
| Reason | Classify a public amendment, propose a typed expression and request independent review. Verify literal citations against archived bytes. | [Extraction checks](../internal/agent/extract_test.go), [policy schema](../internal/policy/schema.go) |
| Connect | Join the monitored release, candidate history, scoped UI and nine MCP tools using the same run identifiers, bound to the active scheme. Reviewers switch IN ↔ IE at runtime in the same build. | [Authenticated routes](../internal/httpapi), [independent client](../internal/mcp/probe.py), [scheme switching](schemes.md#choose-a-scheme-in-a-workspace) |
| Act | Compare every household at one date in either scheme. Keep earlier decisions and hold changed or ambiguous cases after approval. | [Evaluator](evaluator.md), [hold logic](../internal/impact/holds.go), [architecture](architecture.md) |
| Prove | Match the independent key, refuse stale approval and recover interrupted sandbox cleanup without another execution. | [Replay](../tests/e2e/replay_test.go), [failure injection](../tests/e2e/failure_test.go) |

## Storyboard (target chapters)

One final captioned video at [demo/walkthrough.mp4](demo/walkthrough.mp4) — produced under issue #61 — follows this shared storyboard, and the transcript produced under #61 follows the same chapters. Timestamps are targets (total under three minutes); actual timings land with that video. Demonstration stills from a local packaged replay instance are under [demo/stills/](demo/stills/).

| Target | Chapter |
|---|---|
| 0:00 | Title — one shared engine, many schemes: add a scheme as bundle data plus a small adapter only for a new source format (`docs/onboarding-scheme.md`, ferry proof). |
| 0:08 | Selector switch IN ↔ IE in the header (jurisdiction, name, date, mode) in the same deployed build. |
| 0:25 | Ireland: gov.ie historical inbox, cited diff, `SYN-IE-028` 8th-birthday boundary, `SYN-IE-034` unresolved missing-date-of-birth guidance, counts 98/100/2, reviewer approval step. |
| 0:55 | India: PM-JAY senior expansion review, preview 50/149/1, `SYN-003` boundary, hold clear with reason, Malayalam draft labelled replay-simulated and approve-not-sent. |
| 1:35 | Evidence cards: Wellknown matched receipts (Ireland live invocations); #59 India extraction + Sandcovery receipts; honest Ireland note — pinned-text extraction attempts refused, fresh-HTML live trace `VERIFIED`, workspace replay uses pinned evidence. |
| 2:00 | MCP `tools/list` (nine tools) and `explain_case` SYN-003 returning the `scheme: pmjay` envelope. |
| 2:25 | Close: synthetic cases only, no public-impact claim; licensing and submission decisions stay with the owner. |

## Human+Tech Week

A caseworker can check the cited rule on the same screen as the comparison and inspect a missing fact without treating it as a denial. Approval of a policy, clearance of a hold and approval of a Malayalam draft are distinct human decisions. The assistant cannot perform any of them. Ripple sends nothing.

A first pilot could pair an NGO benefits desk with a programme specialist. Start with synthetic cases in parallel with manual review. Compare missed changes, disagreements, time per review and accessibility feedback. Require independent validation of the full scheme, privacy safeguards and a correction process before considering real records. The replay measures case counts only. It provides no evidence of time saved or benefits delivered.

## Verified scope through 13 December 2026

| Integration | Evidence and limits |
|---|---|
| PM-JAY | [Official source and excerpt checksum](sources.md). The demo uses a synthetic listing and the archived passage. The date and earlier coverage result are simplified assumptions. |
| Scheme switching | One deployed build serves `pmjay` (IN, 2024-10-29) and `ireland` (IE, 2023-08-11), switched at runtime in the header selector and persisted across restarts; requests and MCP results are bound to the active scheme and cross-scheme IDs are refused. See [schemes](schemes.md#choose-a-scheme-in-a-workspace). |
| Ireland guidance | The optional `GuidanceAdapter` (Ireland; PM-JAY shows no panel) advises register vs extended vs none vs unclear from documented facts only, without changing verdicts; `SYN-IE-028` (8th birthday) is no-follow-up and `SYN-IE-034` (missing date of birth) is unclear. See [registration guidance](sources-ireland.md#registration-guidance-t97-69). |
| Extensibility | A fictional ferry scheme onboarded with data files and a test-only adapter passes HTTP replay, approval and the standalone evaluator with no shared-engine changes; staged `results.json` digests: ferry `cacd9bda…bc9ac`, PM-JAY `ce477416…364b`, Ireland `38c70d36…c7`. See [onboarding](onboarding-scheme.md#what-this-change-touched-issue-70). |
| SubQ Savant via OpenCode Go | [Client](../internal/agent/client.go) targets `subq-savant-1.4-free`. The [live results](extraction.md) record real extraction and review calls, including a refusal of the full release. The demo uses simulated replies. The [readiness report](readiness.md) records permitted use and data terms. |
| Keel and Sandcovery | One [live evaluation](sandbox-evidence.md) matched the offline result on all 200 cases, and the sandbox was destroyed. [Runner tests](../internal/impact/runner_test.go) exercise staging, cancellation and cleanup through a fake provider. The replay UI uses the linked Go evaluator in process. |
| Ireland live trace | [Dated record](live-ireland.md), 13 December 2026: Wellknown FetchRouter invocations matched the S.I. 401/2023 clause (37 words) and a gov.ie passage (32 words) against fresh official fetches. Earlier pinned-text extraction attempts were refused and produced no candidate; a fresh gov.ie HTML candidate then passed independent review, matched offline and in a destroyed Sandcovery sandbox (98/100/2). The workspace replay uses pinned historical evidence. |
| Wellknown | [Live discovery and invocation](discovery.md) matched all 37 words of the Irish commencement clause through Fetch Router. PIB used direct retrieval. [Faceabot translated a generic template into Malayalam](translation.md) and Ripple inserted the case ID locally. [Outreach replay](../internal/outreach/replay.go) simulates discovery and Malayalam translation. It fills case values locally. |
| MCP | An [external Python client](mcp.md#external-replay-verification) discovered [Ripple Policy Review](https://wellknown.network/agents/ripple-policy-review) on Wellknown, authenticated with Bearer tokens and listed all nine tools. The hosted replay matched the UI API on run ID, all four counts and both decision traces and citations for SYN-003. Reviewer isolation and immediate rate limits passed. |
| Delivery | [Docker smoke](../deploy/smoke.py) verified authentication, preview, restart persistence and evaluator integrity. The [restart, backup and restore drill](drill-evidence.md) (#60, 13 December 2026) verified interruption recovery and byte-identical isolated restore locally and on the hosted replay. [CI](../.github/workflows/verify.yml) runs browser, race, evaluator and container checks. The [hosted replay](https://ripple.nryn.dev/) requires reviewer access. [Deployment evidence](hosting.md) covers HTTPS, authentication, streaming and restart. |

## Contribution and licence inventory

Ripple's application work includes the monitor, cited policy interpreter, review workflow, decision holds, outreach and assistant tools. [Keel v0.10.0](https://github.com/nrynss/keel/tree/v0.10.0) provides reusable SQLite, job and stream support. The separate upstream sandbox contribution covers [bounded runs](https://github.com/nrynss/keel/issues/111), [the Sandcovery provider](https://github.com/nrynss/keel/issues/112) and [a generic offline example](https://github.com/nrynss/keel/blob/v0.10.0/sandbox/example_test.go). Ripple consumes that release. Chaaya 0.7.0 supplies the browser stream adapter.

This inventory covers direct runtime dependencies from [go.mod](../go.mod) and the [npm lockfile](../web/package-lock.json), based on the installed package notices.

| Component | Published notice |
|---|---|
| Keel, Chaaya | Apache-2.0 |
| DoltLite driver | Apache-2.0 extensions and public-domain SQLite |
| MCP Go SDK | Mixed MIT and Apache-2.0 code during relicensing. The SDK separately identifies CC BY 4.0 documentation. |
| Go x/net | BSD-3-Clause |
| Svelte, Lucide | MIT for Svelte. Lucide carries ISC and MIT notices for Feather-derived icons. |
| DM Sans, Manrope, Noto Sans Malayalam | SIL Open Font License 1.1 |

## Release checklist

### Verified deliverables

- [x] Rebuilt the frontend and both Go binaries from a clean export. [Smoke instructions](demo.md#reproduce-the-evidence) produce a scrubbed JSON manifest.
- [x] Matched all 200 synthetic outcomes, including the 70th birthday and both missing-date paths. Verified the three separate human decisions and persistence across restarts.
- [x] Prepared the cover, eight-slide extensibility-led deck and demonstration stills under [demo/stills/](demo/stills/). The final captioned video and transcript are produced under #61 to the [storyboard](#storyboard-target-chapters) above (under three minutes); this change does not produce them. Browser checks include keyboard navigation on narrow screens.

### Owner actions before publication

- [ ] Check the [official event page](https://lablab.build/ai-hackathons/agent-stack-48-ai-agents-hackathon) for final rules, build window, media limits and deadline. The project plan lists 13 December 2026 at 21:30 IST.
- [ ] Select a project licence. Ripple has no root licence file yet. Review transitive and container notices, font and icon credits, source excerpt permissions and media rights. Audit the complete Git history, build logs and media for credentials and private records before approving public visibility.
- [ ] Approve repository publication and the demo URL for submission. Arrange individual reviewer access and verify the links from the intended review network. The loopback address is for local evaluation only.
- [ ] If claiming live integrations, obtain permission and capture dated, scrubbed evidence of provider use, limits and cleanup. Verify any [Wellknown listing](mcp.md#wellknown-listing) from an external client. Label any remaining simulations explicitly.
- [ ] Enter the track and special category above. Suggested tags include Go, Svelte, Keel and MCP. Describe Sandcovery, Wellknown and SubQ Savant according to the verified scope. Upload the assets, verify permissions on all links, obtain the owner's approval and submit.
