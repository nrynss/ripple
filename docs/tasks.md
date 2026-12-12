# Task index

[Board](https://github.com/users/nrynss/projects/2/views/1) · [Implementation plan](implementation.md) · [Overview](../README.md)

Dependencies are also recorded as GitHub issue relationships. Tasks without prerequisites can start independently.

## P1 Foundation and fixtures

Establish Go service, standalone evaluator, data contracts, synthetic cases and the Svelte workspace.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T1.1 Bootstrap the service and independent evaluator](https://github.com/nrynss/ripple/issues/1) | None | M | mid |
| [T1.2 Assemble an auditable amendment and synthetic case corpus](https://github.com/nrynss/ripple/issues/2) | None | M | mid |
| [T1.3 Create the caseworker application shell](https://github.com/nrynss/ripple/issues/3) | None | M | mid |
| [T1.4 Prove DoltLite and Keel SQLite coexist](https://github.com/nrynss/ripple/issues/4) | T1.1 | M | frontier |

## P2 Policy engine

Interpret typed expressions with uncertainty, prove rule changes against independent fixtures and reproduce a comparison offline.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T2.1 Define and validate the closed policy JSON format](https://github.com/nrynss/ripple/issues/5) | T1.1 | M | frontier |
| [T2.2 Implement three-valued evaluation and clause traces](https://github.com/nrynss/ripple/issues/6) | T2.1, T1.2 | M | frontier |
| [T2.3 Compare versions and test expansion invariants](https://github.com/nrynss/ripple/issues/7) | T2.2 | M | mid |
| [T2.4 Ship a single-command offline evaluation contract](https://github.com/nrynss/ripple/issues/8) | T2.3 | M | mid |

## P3 Monitoring and review history

Detect official amendments, reconcile evidence and store versioned proposals with explicit human approval.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T3.1 Monitor official listings and replay archived documents](https://github.com/nrynss/ripple/issues/9) | T1.2, T1.4 | M | mid |
| [T3.2 Extract cited candidates with Muse Spark through OpenCode Go](https://github.com/nrynss/ripple/issues/10) | T2.1, T3.1 | M | frontier |
| [T3.3 Commit candidate branches and expose evidence diffs](https://github.com/nrynss/ripple/issues/11) | T1.4, T3.2 | M | frontier |
| [T3.4 Bind human approval to verified evidence and recover activation](https://github.com/nrynss/ripple/issues/14) | T3.3, T4.2 | M | frontier |

## P4 Sandbox and impact

Run the Go evaluator through Keel and Sandcovery, recover interrupted work and explain each affected case.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T4.1 Execute ripple-eval through Keel Sandcovery](https://github.com/nrynss/ripple/issues/12) | T2.4, T1.4 | M | frontier |
| [T4.2 Validate manifests and recover interrupted runs](https://github.com/nrynss/ripple/issues/13) | T4.1, T3.3 | M | frontier |
| [T4.3 Hold affected decisions and build an explanation API](https://github.com/nrynss/ripple/issues/15) | T3.4 | M | mid |

## P5 Caseworker workspace

Review amendments, inspect impact and approve outreach without disclosing household data to external tools.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T5.1 Serve scoped review routes and recoverable job progress](https://github.com/nrynss/ripple/issues/16) | T1.4, T3.3, T4.2 | M | frontier |
| [T5.2 Build the amendment inbox and human approval screen](https://github.com/nrynss/ripple/issues/17) | T1.3, T5.1, T3.4 | M | mid |
| [T5.3 Render impact groups and individual case traces](https://github.com/nrynss/ripple/issues/18) | T5.2, T4.3 | M | mid |

## P6 Discovery and MCP

Discover trustworthy tools, expose scoped assistant capabilities and verify external interoperability.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T6.1 Resolve and verify Wellknown capabilities](https://github.com/nrynss/ripple/issues/19) | T1.1 | M | mid |
| [T6.2 Review localized outreach templates without sending](https://github.com/nrynss/ripple/issues/20) | T6.1, T5.3 | M | mid |
| [T6.3 Expose scoped MCP tools and verify discovery](https://github.com/nrynss/ripple/issues/21) | T5.1, T4.3, T6.1, T6.2 | M | frontier |

## P7 Verification and delivery

Prove the complete workflow with synthetic data, deploy, document and prepare the competition entry.

| Issue | Requires | Size | Tier |
|---|---|---|---|
| [T7.1 Exercise end-to-end replay and failure recovery](https://github.com/nrynss/ripple/issues/22) | T6.3 | M | frontier |
| [T7.2 Package the embedded service and sandbox artifact](https://github.com/nrynss/ripple/issues/23) | T5.1, T1.3 | M | mid |
| [T7.3 Prepare the public review package and competition entry](https://github.com/nrynss/ripple/issues/24) | T7.1, T7.2 | S | mid |
