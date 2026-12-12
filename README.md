# Ripple

**When a welfare rule changes, find the people it affects.** Ripple watches official sources, opens an amendment for review, and shows a caseworker which decisions need another look.

**Project status** · Design and implementation backlog. The application is under development.

[Task Board](https://github.com/users/nrynss/projects/2/views/1) · [Issues Table](https://github.com/users/nrynss/projects/2/views/2) · [Implementation plan](docs/implementation.md) · [Task index](docs/tasks.md)

## Working from the board

Use Ready for work with no open prerequisites. Check the linked issues before starting a task. Claim it in the project, move it to In progress and link the pull request to the issue. Close it when its acceptance checks pass. Review newly unblocked tasks for Ready. The live board holds current status.

Size describes the scope of the change. Tier suggests the level of reasoning required. Each task identifies its files, required inputs and verification steps. Use the implementation plan for shared contracts. Keep credentials and unapproved private data out of source control and tests.

## Phases

| Milestone | Tasks | Outcome |
|---|---:|---|
| [P1 Foundation and fixtures](https://github.com/nrynss/ripple/milestone/1) | 4 | Establish Go service, standalone evaluator, data contracts, synthetic cases and the Svelte workspace. |
| [P2 Policy engine](https://github.com/nrynss/ripple/milestone/2) | 4 | Interpret typed expressions with uncertainty, prove rule changes against independent fixtures and reproduce a comparison offline. |
| [P3 Monitoring and review history](https://github.com/nrynss/ripple/milestone/3) | 4 | Detect official amendments, reconcile evidence and store versioned proposals with explicit human approval. |
| [P4 Sandbox and impact](https://github.com/nrynss/ripple/milestone/4) | 3 | Run the Go evaluator through Keel and Sandcovery, recover interrupted work and explain each affected case. |
| [P5 Caseworker workspace](https://github.com/nrynss/ripple/milestone/5) | 3 | Review amendments, inspect impact and approve outreach without disclosing household data to external tools. |
| [P6 Discovery and MCP](https://github.com/nrynss/ripple/milestone/6) | 3 | Discover trustworthy tools, expose scoped assistant capabilities and verify external interoperability. |
| [P7 Verification and delivery](https://github.com/nrynss/ripple/milestone/7) | 3 | Prove the complete workflow with synthetic data, deploy, document and prepare the competition entry. |

**Submission deadline** · 13 December 2026, 21:30 IST
