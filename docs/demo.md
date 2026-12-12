# Walk through the PM-JAY replay

[Video · 1 min 44 sec](demo/walkthrough.mp4) · [Timestamped transcript](demo/transcript.md) · [PDF slides](demo/Ripple.pdf) · [Editable slides](demo/Ripple.pptx) · [Cover](demo/cover.png)

The silent video uses captioned captures from the authenticated workspace. The transcript covers the same decisions without requiring video playback. The recorded source is real. All households are synthetic, and provider calls in the replay use local fixtures.

## Start the workspace

Use a clean checkout on Linux amd64 with Bash, Go 1.27.1 or newer in the 1.27 series, a C compiler, zlib development headers, Node.js 24.24 or newer and npm. The first build downloads pinned dependencies. The replay runs locally without provider credentials.

From the repository root, build the frontend **before** the service so Go embeds its assets. The standalone evaluator builds without cgo.

```bash
run=$(mktemp -d)
(cd web && npm ci --no-audit --no-fund && npm run build)
CGO_ENABLED=0 go build -trimpath -o "$run/ripple-eval" ./cmd/ripple-eval
CGO_ENABLED=1 go build -o "$run/ripple" ./cmd/ripple
```

In the same Bash session, choose a disposable password of at least 16 ASCII letters or digits. The prompt hides input. Use the local account `reviewer`.

```bash
(
  set +x
  read -rsp 'Local reviewer password: ' password
  printf '\n'
  [[ "$password" =~ ^[A-Za-z0-9]{16,}$ ]] || exit 1
  export RIPPLE_REVIEWERS="{\"reviewer\":\"$password\"}"
  export RIPPLE_MODE=replay RIPPLE_TENANT=demo RIPPLE_DATA_DIR="$run/data"
  export RIPPLE_EVALUATOR="$run/ripple-eval" RIPPLE_ADDR=127.0.0.1:18742
  unset RIPPLE_MCP_TOKENS
  exec "$run/ripple"
)
```

Open [the local demo](http://127.0.0.1:18742/) and sign in with HTTP Basic authentication. Use a private browser window and close it afterward to discard cached credentials. The [health endpoint](http://127.0.0.1:18742/health) works without a login. Keep HTTP on loopback. See [operations](operations.md) for Docker, protected secrets and TLS.

Stop with Ctrl+C. Rerun the second block with the same password to inspect persisted decisions. Start both blocks again for a fresh replay. The temporary directory holds the binaries, synthetic decisions, approvals and public evidence. For a read-only example, run `npm run dev` in `web/` after installing dependencies and open the address Vite prints.

## Follow one decision

| Screen | Action | Expected evidence |
|---|---|---|
| Inbox | Choose **Review amendment**. | Historical replay and synthetic data indicators, the official release and earlier coverage assumption. |
| Rule review | Compare the clauses and choose **Run preview**. | The age threshold is 70. The new expression preserves prior coverage. Wait for a verified preview. |
| Impact | Filter to newly eligible and open **SYN-003**. Then inspect **SYN-005** in the unclear group. | The first subject turns 70 on 29 October 2024. The second has no birth date and no prior coverage. The traces show why their outcomes differ. |
| Rule review | Return and choose **Approve amendment**. | The exact reviewed version becomes active. A changed candidate or stale preview blocks approval. |
| Impact | Find **SYN-003** again. Record a reason such as “Verified the birthday against the cited age test” and **Clear hold**. | The 51 holds drop to 50. Reload to verify the reviewer and reason. Leave SYN-005 open. |
| Outreach | Choose **Open draft**, compare English and Malayalam, then **Approve draft**. | The translation uses a local fixture. Approval records the exact draft and decision version. No message is sent. |

Tab through the navigation and controls. Use Enter to activate a case, Escape to close its details and the arrow keys in the group selector. If a browser is unavailable, the [transcript](demo/transcript.md) and [source table](sources.md#synthetic-comparison) show the boundary cases.

## Reproduce the evidence

From the repository root, run the following in the same shell as the build.

```bash
./scripts/smoke.sh > "$run/manifest.json"
cat "$run/manifest.json"
go test -count=1 ./testdata/cases ./...
```

Expect **50 newly eligible, 149 unchanged, one unclear and zero losing eligibility**. The smoke suite stages the policy bytes saved by DoltLite. A [direct run against the original files](evaluator.md) can produce a different digest because formatting changes the input hashes. Compare identical bytes with the same build when checking reproducibility.

For an assistant demonstration, follow the [independent Python client probe](mcp.md#verify-interoperability). It starts its own local service, lists nine tools and checks the run identifier and counts against the browser API. On a configured reviewer session, call `get_impact_preview`, then `explain_case` with that run ID and `SYN-003`. The assistant cannot clear the hold or approve the amendment.
