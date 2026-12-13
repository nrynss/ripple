# Ripple

**When a welfare rule changes, which decisions need another look?** Ripple helps a caseworker compare a cited amendment with the previous rule, check every household and review the affected decisions before drafting any outreach.

[Watch the 1:44 walkthrough](docs/demo/walkthrough.mp4) · [Read the transcript](docs/demo/transcript.md) · [View the slides](docs/demo/Ripple.pdf) · [Run the demo](docs/demo.md)

[![Ripple's amendment inbox with a historical replay of senior coverage and a preview of the 200 synthetic households](docs/demo/cover.png)](docs/demo.md)

## One rule change, 51 decisions to check

India's [29 October 2024 announcement](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3) expanded AB PM-JAY coverage to people aged 70 and older. Ripple's historical replay starts with a simplified prior coverage result and applies the new age test on the launch date.

| Outcome | Synthetic households | What the caseworker sees |
|---|---:|---|
| Newly eligible | 50 | SYN-003 turns 70 that day. Its previous decision needs review. |
| Losing eligibility | 0 | The expansion preserves all prior positive decisions. |
| Unchanged | 149 | SYN-006 keeps prior coverage despite a missing birth date. |
| Unclear | 1 | SYN-005 has neither a birth date nor prior coverage. A person must check the missing fact. |

All 200 outcomes match an [independent answer key](testdata/cases/answers.json). These are **synthetic cases**. The [source notes](docs/sources.md) explain the assumptions. This prototype cannot determine actual entitlement.

## Try it

[Open the hosted replay](https://ripple.nryn.dev/) with a reviewer login or [check its public health](https://ripple.nryn.dev/health). See the [deployment checks](docs/hosting.md) for the release and access details.

[Start the authenticated workspace](docs/demo.md#start-the-workspace) to inspect a diff, run the preview, approve the exact version and clear a hold with a reason. The Malayalam draft needs separate approval. Ripple has no send operation.

For a headless check from the repository root, use Linux amd64, Go 1.27.1 or newer, a C compiler and zlib development headers. The initial build needs access to Go modules.

```sh
./scripts/smoke.sh
```

The [smoke suite](tests/e2e) runs the replay twice, checks the UI and assistant against the same decisions, tests interrupted work and rejects a changed candidate. It prints a JSON manifest with hashes and totals. No provider keys are needed.

## How the replay works

1. The [monitor](internal/monitor) archives the official excerpt. The [extraction client](internal/agent) uses recorded inputs and simulated responses to propose and review a rule. Ripple checks citations against the archive and stores the proposal on a DoltLite branch.
2. The [Go evaluator](docs/evaluator.md) validates a closed set of expressions and compares both versions on the same date. Keel manages the workload with a local replay provider. Ripple verifies the complete result against an offline calculation.
3. The Svelte workspace follows progress through Chaaya. A reviewer approves a particular preview and candidate. Ripple preserves earlier decisions, places affected cases on hold and records each clearance separately in the operations database.
4. A simulated translator sees only a generic template. Ripple fills the case identifier locally. A reviewer's [MCP client](docs/mcp.md) can inspect evidence and request a draft. Approval and hold clearance remain human actions.

The [integration and release checklist](docs/submission.md) shows which discovery, model and sandbox results are live and which are simulated. See the [implementation plan](docs/implementation.md), [deployment guide](docs/operations.md), [guide to adding a scheme](docs/schemes.md) and [packaging checks](.github/workflows/verify.yml).

## Development

Use the [task index](docs/tasks.md) and [live board for project members](https://github.com/users/nrynss/projects/2/views/1). Check prerequisites, claim a Ready issue and mark it In progress. Link the PR, test the acceptance criteria and obtain independent review. Commit fixes and review again until clean. After merge, close the issue, update the board and check newly unblocked tasks. Load credentials through the [keyring helper](docs/credentials.md). Keep them and private records out of source control and tests.
