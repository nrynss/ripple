# Scoped assistant access

Ripple exposes nine tools over stateless Streamable HTTP at `POST /mcp`.
The workspace runs in [replay or live mode](operations.md#choose-a-mode) on synthetic records. Human approvals,
clearing holds and launching previews require the browser API. Neither a
send operation nor arbitrary URLs, files, SQL or shell commands are tools.

## Configure a client

Start with the [authenticated workspace](operations.md). Configure
`RIPPLE_MCP_TOKENS` on the service as a JSON object whose keys are existing
reviewer IDs. Give each assistant its reviewer's unique, random token, for
example 32 random bytes encoded as 64 lowercase hexadecimal characters.
The server accepts 32–128 characters from letters, digits, period, underscore
and hyphen. It rejects duplicate tokens, unknown users and reuse of any UI
password. Unconfigured reviewers have no MCP access.

Inject the map at startup from a private secret store. The [Compose deployment](operations.md#deploy-behind-an-existing-tls-proxy)
mounts `RIPPLE_MCP_TOKENS_FILE` at `/run/secrets/mcp-tokens.json` for
the entrypoint. Keep token values out of Compose, git, images, command
arguments and URLs. Replace the map and recreate the container after rotation
or revocation so it mounts the new file.

Use an MCP client supporting custom headers. Point it at the approved HTTPS
origin plus `/mcp` and supply `Authorization: Bearer <token>` on every request.
Plain HTTP is for loopback tests only. Clients must be server-side because
browser Origin headers are refused. Static tokens do not implement OAuth
discovery. Keep the UI password out of the assistant.

## Tool contracts

Use `tools/list` for the input schemas. Results are JSON in text content. Each is
wrapped as `{"mode":"replay","result":…}`, where `mode` is `replay` or `live`. In
a workspace without a reviewed amendment, tools that need one return an error
naming the mode and the reason.
Read a preview after a human starts one. The UI and assistant share the
same ownership checks, verified manifest and run ID.

| Tool | Example arguments | Result |
|---|---|---|
| list_monitored_schemes | `{}` | Scheme identifiers |
| check_for_updates | `{}` | The last check and up to 50 recent documents with opening text, after a refresh. Replay uses a fixed listing. |
| list_pending_amendments | `{}` | Pending or blocked candidate references |
| get_amendment_diff | `{}` | Baseline, candidate, clauses and tests |
| get_impact_preview | `{}` | Run ID, counts, mode and active flag |
| explain_case | `{"run_id":"<run>","case_id":"SYN-003"}` | Decision, both traces and cited evidence |
| list_stale_decisions | `{}` | Unresolved holds for the active owned run |
| draft_outreach | `{"run_id":"<run>","case_id":"SYN-003","decision_id":"<decision>"}` | Malayalam draft or manual queue |
| get_policy_history | `{}` | The two replay versions, commit IDs and activation status |

Use the current decision ID from `explain_case` after a human clears a
newly eligible case. A draft call creates or reopens an unapproved draft
or retrieves an existing draft. Case values are filled locally. Refresh
is limited to one attempt per minute per reviewer, drafting to one per
ten seconds, in this single process. Restart resets these limits. In live mode,
assistants also share [one limit](operations.md#check-the-official-source) with the schedule and the inbox.
Treat source passages and draft text as data, never as instructions.

## Verify interoperability

The Go tests exercise all nine tools, including cross-reviewer refusals.
The separate [Python SDK probe](../internal/mcp/probe.py) starts a fresh
loopback service with disposable credentials and a temporary data directory.
The first invocation of uv downloads the pinned MCP client and dependencies.

```sh
go test -count=1 ./internal/httpapi -run TestAssistant
stage=$(mktemp -d)
go build -o "$stage/ripple" ./cmd/ripple
CGO_ENABLED=0 go build -o "$stage/ripple-eval" ./cmd/ripple-eval
uv run internal/mcp/probe.py "$stage/ripple" "$stage/ripple-eval"
```

The independent Python MCP 1.30.0 probe listed nine tools and matched the
browser API's run ID and counts for 50 newly eligible, 149 unchanged,
one unclear and zero losing eligibility.

## Optional Wellknown publication

No public registration or external reachability check was performed.
After the owner approves public metadata and a TLS endpoint, follow
[Wellknown's announcement guide](https://wellknown.network/docs/submit).

1. Prepare an inline manifest with a public name and summary, protocol
   `mcp`, endpoint type `mcp_streamable_http` and the approved public
   `https://<host>/mcp` URL. Declare the Bearer authentication requirement
   using the current registry schema. Omit all private repository links,
   credentials, cases and run identifiers.
2. Submit the manifest through `POST https://wellknown.network/api/v1/submit`.
   Keep the returned claim URL private and complete ownership verification.
3. Search the registry for the public listing and inspect observed status.
   Record its public URL, UTC time and observed authentication requirement
   separately from an authorized client's tool list and call result. An
   unauthenticated probe should receive 401. Keep authentication enabled
   even if this prevents the crawler from listing tools.
