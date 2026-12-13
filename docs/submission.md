# Ripple · Agent Stack 48 review package

**Proposed entry** · Track 01, specialised agent · Human+Tech Week, Flourishing Cities & Communities and Human+AI Collaboration & Trust.

**Pitch** · A welfare help desk needs to know whose decisions changed after a new rule took effect. Ripple compares the full caseload, explains the difference and leaves approval with the caseworker. In a replay of [India's PM-JAY senior expansion](sources.md), 51 of 200 synthetic decisions require attention. One is unresolved because a birth date is missing.

[Run locally](demo.md) · [Cover](demo/cover.png) · [Video](demo/walkthrough.mp4) · [Accessible transcript](demo/transcript.md) · [Slides](demo/Ripple.pdf) · [Editable deck](demo/Ripple.pptx)

## Track 01

| Stage | Demonstration | Evidence |
|---|---|---|
| Reason | Classify a public amendment, propose a typed expression and request independent review. Verify literal citations against archived bytes. | [Extraction checks](../internal/agent/extract_test.go), [policy schema](../internal/policy/schema.go) |
| Connect | Join the monitored release, candidate history, scoped UI and nine MCP tools using the same run identifiers. | [Authenticated routes](../internal/httpapi), [independent client](../internal/mcp/probe.py) |
| Act | Compare every household at one date. Keep earlier decisions and hold changed or ambiguous cases after approval. | [Evaluator](evaluator.md), [hold logic](../internal/impact/holds.go) |
| Prove | Match the independent key, refuse stale approval and recover interrupted sandbox cleanup without another execution. | [Replay](../tests/e2e/replay_test.go), [failure injection](../tests/e2e/failure_test.go) |

## Human+Tech Week

A caseworker can check the cited rule on the same screen as the comparison and inspect a missing fact without treating it as a denial. Approval of a policy, clearance of a hold and approval of a Malayalam draft are distinct human decisions. The assistant cannot perform any of them. Ripple sends nothing.

A first pilot could pair an NGO benefits desk with a programme specialist. Start with synthetic cases in parallel with manual review. Compare missed changes, disagreements, time per review and accessibility feedback. Require independent validation of the full scheme, privacy safeguards and a correction process before considering real records. The replay measures case counts only. It provides no evidence of time saved or benefits delivered.

## Verified scope through 13 December 2026

| Integration | Evidence and limits |
|---|---|
| PM-JAY | [Official source and excerpt checksum](sources.md). The demo uses a synthetic listing and the archived passage. The date and earlier coverage result are simplified assumptions. |
| SubQ Savant via OpenCode Go | [Client](../internal/agent/client.go) targets `subq-savant-1.4-free`. The [live results](extraction.md) record real extraction and review calls, including a refusal of the full release. The demo uses simulated replies. The [readiness report](readiness.md) records permitted use and data terms. |
| Keel and Sandcovery | One [live evaluation](sandbox-evidence.md) matched the offline result on all 200 cases, and the sandbox was destroyed. [Runner tests](../internal/impact/runner_test.go) exercise staging, cancellation and cleanup through a fake provider. The replay UI uses the linked Go evaluator in process. |
| Wellknown | [Live discovery and invocation](discovery.md) matched all 37 words of the Irish commencement clause through Fetch Router. PIB used direct retrieval. [Faceabot translated a generic template into Malayalam](translation.md) and Ripple inserted the case ID locally. [Outreach replay](../internal/outreach/replay.go) simulates discovery and Malayalam translation. It fills case values locally. |
| MCP | An [external Python client](mcp.md#external-replay-verification) discovered [Ripple Policy Review](https://wellknown.network/agents/ripple-policy-review) on Wellknown, authenticated with Bearer tokens and listed all nine tools. The hosted replay matched the UI API on run ID, all four counts and both decision traces and citations for SYN-003. Reviewer isolation and immediate rate limits passed. |
| Delivery | [Docker smoke](../deploy/smoke.py) verified authentication, preview, restart persistence and evaluator integrity. [CI](../.github/workflows/verify.yml) runs browser, race, evaluator and container checks. The [hosted replay](https://ripple.nryn.dev/) requires reviewer access. [Deployment evidence](hosting.md) covers HTTPS, authentication, streaming and restart. |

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
- [x] Prepared the cover, six-slide deck, 1 minute 44 second captioned video and transcript. Browser checks include keyboard navigation on narrow screens.

### Owner actions before publication

- [ ] Check the [official event page](https://lablab.build/ai-hackathons/agent-stack-48-ai-agents-hackathon) for final rules, build window, media limits and deadline. The project plan lists 13 December 2026 at 21:30 IST.
- [ ] Select a project licence. Ripple has no root licence file yet. Review transitive and container notices, font and icon credits, source excerpt permissions and media rights. Audit the complete Git history, build logs and media for credentials and private records before approving public visibility.
- [ ] Approve repository publication and the demo URL for submission. Arrange individual reviewer access and verify the links from the intended review network. The loopback address is for local evaluation only.
- [ ] If claiming live integrations, obtain permission and capture dated, scrubbed evidence of provider use, limits and cleanup. Verify any [Wellknown listing](mcp.md#wellknown-listing) from an external client. Label any remaining simulations explicitly.
- [ ] Enter the track and special category above. Suggested tags include Go, Svelte, Keel and MCP. Describe Sandcovery, Wellknown and SubQ Savant according to the verified scope. Upload the assets, verify permissions on all links, obtain the owner's approval and submit.
