# Walk through the replay: Ireland and PM-JAY

[Video · 2 min 20 sec](demo/walkthrough.mp4) · [Timestamped transcript](demo/transcript.md) · [PDF slides](demo/Ripple.pdf) · [Editable slides](demo/Ripple.pptx) · [Cover](demo/cover.png)

The silent video uses captioned captures from the authenticated workspace of a locally packaged replay build. It switches one engine between Ireland's GP visit card expansion and India's PM-JAY senior expansion, then shows labelled evidence cards and a live MCP call. The [transcript](demo/transcript.md) covers the same decisions without requiring video playback. The recorded source passages are real; all households are synthetic. Provider calls inside the replay use local fixtures, and the Malayalam translator in the replay is a labelled simulation — earlier live provider traces are shown only as dated evidence cards. The final seconds show the deployed replay's public health endpoint, labelled as such.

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

## Follow both decisions

Start on PM-JAY if you like, then switch scheme in the header. The header shows jurisdiction, scheme name, evaluation date and mode for the active scheme.

| Screen | Action | Expected evidence |
|---|---|---|
| Inbox (Ireland) | Switch **Scheme** to Ireland, then choose **Review amendment**. | IE · Ireland GP Visit Card (children) · 11 August 2023, the historical gov.ie release and earlier coverage assumption. |
| Rule review (Ireland) | Open **Compare complete expressions and citations**, then choose **Run preview**. | The expansion adds age under 8 from the cited passage; the new expression preserves prior coverage. Wait for a verified preview. |
| Impact (Ireland) | Open **SYN-IE-028**, then filter to Unclear and open **SYN-IE-034**. | 98 newly eligible, 100 unchanged, 2 unclear, 0 losing eligibility. SYN-IE-028 turns 8 on the evaluation date and stays unchanged. SYN-IE-034 has no birth date and its guidance is unclear. |
| Rule review (Ireland) | Return and choose **Approve amendment**. | The exact reviewed version becomes active in this replay. A changed candidate or stale preview blocks approval. |
| Inbox / Rule review (PM-JAY) | Switch back to AB PM-JAY, compare the clauses and choose **Run preview**. | IN · AB PM-JAY · 29 October 2024. The age threshold is 70 and the new expression preserves prior coverage. |
| Impact (PM-JAY) | Choose **Approve amendment** in rule review, then open **SYN-003** in Impact. | 50 newly eligible, 149 unchanged, 1 unclear, 0 losing eligibility. SYN-003 turns 70 on 29 October 2024, so the earlier rule excluded it and the expansion includes it. |
| Impact (PM-JAY) | Record a reason such as “Verified the birthday against the cited age test” and **Clear hold** for SYN-003. | The 51 holds drop to 50. Reload to verify the reviewer and reason. Leave the unclear case open. |
| Outreach (PM-JAY) | Choose **Open draft**, compare English and Malayalam, then **Approve draft**. | The screen labels this **Replay tool · demo/translate** with the case ID inserted locally: a simulated provider, not a live translation call. Approval records the exact draft and decision version. No message is sent. |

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

## Record the submission video

The published walkthrough was recorded from a local packaged build — not from the deployed host — with Playwright driving the real UI. The recording is reproducible offline except for the optional deployed health segment. It requires a fresh replay state (the script runs previews and approvals and asserts each step), FFmpeg for post-production, and Chromium via Playwright (`CHROMIUM_PATH` may point at a headless-shell build).

Build the image and start a disposable instance with two generated reviewers (`demo-a` records; `demo-b` is kept for the separate-account check below). Credentials are written only to a private temporary directory and passed to the recorder through the environment; they are never printed.

```bash
docker build --platform=linux/amd64 -t ripple:local .
export run=$(mktemp -d); chmod 700 "$run"
python3 -c 'import json,os,secrets,pathlib; d=pathlib.Path(os.environ["run"]); (d/"reviewers.json").write_text(json.dumps({"demo-a":secrets.token_hex(24),"demo-b":secrets.token_hex(24)})); (d/"mcp-tokens.json").write_text(json.dumps({"demo-a":secrets.token_hex(32)})); [p.chmod(0o444) for p in (d/"reviewers.json", d/"mcp-tokens.json")]'
docker run -d --rm --name ripple-demo --read-only --tmpfs /tmp \
  --mount "type=bind,src=$run/reviewers.json,dst=/run/secrets/reviewers.json,readonly" \
  --mount "type=bind,src=$run/mcp-tokens.json,dst=/run/secrets/mcp-tokens.json,readonly" \
  -e RIPPLE_SECRET_MODE=replay \
  --mount type=volume,src=ripple-demo-data,dst=/data \
  -e RIPPLE_TENANT=demo -e RIPPLE_MODE=replay \
  -p 127.0.0.1:18743:8080 ripple:local
for i in $(seq 1 20); do curl -fsS http://127.0.0.1:18743/health && break; sleep 0.5; done
```

Record from `web/` after `npm ci` and `npx playwright install chromium`
(or set `CHROMIUM_PATH` to an existing headless-shell build). The script reads `DEMO_REVIEWER_PASSWORD` and `DEMO_MCP_TOKEN` from the environment, asserts every chapter (scheme switch, previews, counts, case details, hold clearance, draft approval, and the live MCP `tools/list` + `explain_case` calls), and prints chapter timestamps as JSON. Browser-origin MCP calls are refused by design, so the script calls MCP server-side from Node and renders the result; the token stays in the `Authorization` header and is never rendered. Unset `DEMO_INCLUDE_DEPLOYED` for a fully offline recording (the deployed health segment is then skipped).

```bash
(cd web && npm ci --no-audit --no-fund)
export DEMO_REVIEWER_PASSWORD=$(python3 -c 'import json,os; print(json.load(open(os.environ["run"]+"/reviewers.json"))["demo-a"])')
export DEMO_MCP_TOKEN=$(python3 -c 'import json,os; print(json.load(open(os.environ["run"]+"/mcp-tokens.json"))["demo-a"])')
(cd web && DEMO_BASE_URL=http://127.0.0.1:18743 DEMO_REVIEWER_ID=demo-a \
  DEMO_OUT_RAW=/tmp/walkthrough.webm DEMO_INCLUDE_DEPLOYED=1 npm run record:demo)
```

Post-produce with FFmpeg: H.264 with faststart, then a cover frame from the title card. Confirm the duration is under 180 seconds and a video stream exists.

```bash
ffmpeg -y -i /tmp/walkthrough.webm -c:v libx264 -preset medium -crf 20 -pix_fmt yuv420p -movflags +faststart docs/demo/walkthrough.mp4
ffmpeg -y -ss 4 -i docs/demo/walkthrough.mp4 -frames:v 1 docs/demo/cover.png
ffprobe -v error -show_entries format=duration -show_entries stream=codec_name docs/demo/walkthrough.mp4
test $(ffprobe -v error -show_entries format=duration -of csv=p=0 docs/demo/walkthrough.mp4 | cut -d. -f1) -lt 180
```

Stop the instance and remove its volume and credential directory when done: `docker rm -f ripple-demo`, `docker volume rm ripple-demo-data`, `rm -rf "$run"`.

### Recording verification, 13 December 2026

Recorded as above from image built from this tree. Actual chapter times are in the [transcript](demo/transcript.md): title 0:00, scheme switch 0:09, Ireland to 0:51, India to 1:19, evidence cards 1:31 and 1:40, MCP 1:51, close 2:05, deployed health 2:13; ffprobe duration 140.4 seconds (2 min 20 sec), 1280×720 H.264, silent with the caption bar carrying the narration. The Ireland card states the honest scope: the video shows the pinned historical replay, while the 13 December 2026 live Ireland trace is separate recorded evidence ([live-ireland.md](live-ireland.md)).

Verified before teardown, against the same disposable instance:

- A fresh browser context signed in as the second generated reviewer (`demo-b`) loaded the workspace (200; anonymous `/` returned 401), and the re-recorded `docs/demo/walkthrough.mp4` was probed at 140.40 s with its evidence-card frame inspected.
- An unauthenticated request to `/` returned 401.
- Extracted frames at the title, case dialogs, Malayalam draft, evidence cards, MCP card and health segment were inspected: no passwords, tokens or private screens appear. The disposable reviewer ID is visible in ordinary UI text (for example "Approved by demo-a"); the account and its volume were destroyed after recording.
- The generated password and token values do not appear in `web/record-demo.mjs`, `web/package.json` or the chapters output.
