# Operating Ripple

The packaged workspace serves one tenant in the mode you choose. No build or
test here contacts a paid provider.

## Choose a mode

Set `RIPPLE_MODE` to `replay` or `live`. There is no default, and a configured
workspace refuses to start without one. The mode appears on every screen, in
job progress, in run manifests and in every [assistant result](mcp.md#tool-contracts).

| | `replay` | `live` |
|---|---|---|
| Source | The archived PM-JAY release | Official PIB releases, on a [schedule](#check-the-official-source) or on request |
| Extraction | Recorded replies | SubQ Savant, with `OPENCODE_API_KEY` |
| Sandbox | The linked evaluator, in process | Sandcovery, with `SANDCOVERY_API_KEY` |
| Translation | A local fixture | [Faceabot via Wellknown](translation.md), with manual fallback |

Replay ignores provider keys in the environment and makes no network calls.
Live lists each missing setting under **Unavailable** and keeps the rest of the
workspace and `/health` running. It never shows replay data in place of a
missing result.

### Review a Malayalam draft

After approval of the amendment, clear a newly eligible case's hold with a
reason. In Outreach, choose **Open draft**. In live mode, creating a draft
can call Faceabot through Wellknown. Only the generic English template and
language codes leave Ripple. The assistant's draft tool uses the same path.

Compare the English and Malayalam before choosing **Approve draft**. Check
that people aged exactly 70 are included. If the wording is wrong, leave the
draft unapproved. The manual queue has no approval action. A change to the
source wording regenerates a pending draft on open. Approved history retains
the original wording and reviewer. Ripple has no delivery operation.

### Verify a public release

In the live Inbox, choose **Verify via Wellknown** for a pending release.
Ripple sends the public URL to the approved retrieval tool and checks a
passage against the official archive. See [verified results and fallback
behavior](discovery.md). The check is optional and never changes a draft.

### Draft a live amendment

A live workspace starts without an amendment. On the Inbox screen, enter the PRID
number from a Press Information Bureau address. If the release does not state an
effective date, enter the one you have confirmed. Ripple fetches that release from
the official site, archives it and drafts in the background. The
model receives that public text and the date, and nothing about your cases. See the [live extraction results](extraction.md).

- A draft needs an exact quotation from the archived release, a separate model
  review and Ripple's own checks. Otherwise the request ends with a reason and
  no draft. Nothing falls back to the replay.
- A rule can hold earlier coverage and age limits only. Ripple refuses a quoted
  sentence when it, or the next one, contains a common condition such as
  "except", "unless" or "if". It also refuses a release that mentions an
  exclusion anywhere, such as "not implemented in". It cannot recognize every
  exclusion, so read the whole release before you approve.
- The earlier rule and the synthetic cases are dated 29 October 2024, so no other
  start date is accepted. The cases expect an age limit of 70, so another limit
  fails its preview.
- Rule review names anyone who supplied the date. Check it against the
  release.
- Until someone approves an amendment, a new draft replaces it. You can read the
  same release again. Approval closes the workspace to further drafts.
- If the service stops while the model is answering, the request is marked
  interrupted. It is never repeated automatically. A draft that had already
  passed review is restored without another model call.

The first start ties `RIPPLE_DATA_DIR` to its mode. Use a separate directory or
volume for each. The service refuses to open one in the other mode, and treats
data created before modes existed as a replay. If policy history or documents
remain without `operations.sqlite`, neither mode starts. Restore the whole
directory, or use a new one.

To start live locally, set `RIPPLE_TENANT`, `RIPPLE_DATA_DIR` and
`RIPPLE_EVALUATOR` as in the [demo](demo.md#start-the-workspace). Then load the
keys from the [keyring](credentials.md). The command stops if a named key is
missing, so leave out any you want to run without:

```sh
RIPPLE_MODE=live python3 scripts/credentials.py run \
  OPENCODE_API_KEY SANDCOVERY_API_KEY RIPPLE_REVIEWERS RIPPLE_MCP_TOKENS -- ./ripple
```

Live waits up to two seconds for Sandcovery to confirm that earlier sandboxes
were removed, then starts and keeps checking.

## When a sandbox is unaccounted for

The live sandbox is unavailable while any earlier run may have left one behind.
This applies at startup and to a run that fails while the service is up. Ripple
checks again every 30 seconds and offers the sandbox once the check passes, so
no restart is needed. It never repeats the create or the execution.

| What happened | What clears it |
|---|---|
| Cleanup failed, and the sandbox ID is recorded | Sandcovery reports the sandbox gone, or accepts another destroy |
| The create failed or its reply was lost, so there is no ID | Four minutes have passed, and Sandcovery lists no running sandbox for this key created since the day before the run |

Four minutes is the three-minute lifetime plus one for teardown and clock
differences. Sandcovery [enforces the lifetime](sandbox-evidence.md#lost-create-reply)
even when the client never learned the ID. A create that Sandcovery refused
outright, for example for lack of credit, waits the same four minutes. If the
operations database cannot save how a run ended, new runs wait until it can.

Before changing the Sandcovery key, wait until no run is active and the sandbox is
available. Another key cannot see an earlier sandbox, so it would look removed.

Ripple does not destroy a listed sandbox that it cannot identify, because another
program may own it. Give each workspace its own Sandcovery key, or such a sandbox
keeps Ripple's unavailable until it ends. If the sandbox stays unavailable for
longer than five minutes, check the connection and the key, then look for a
running sandbox in the Sandcovery dashboard.

## Check the official source

Live reads today's PIB listing at startup and every 30 minutes. Set
`RIPPLE_POLL_INTERVAL` to a duration from `10m` to `2h`, or to `0` for manual
checks only. The live inbox shows the last check, its result and recent releases,
with a **Check now** button. Replay has no schedule and never contacts PIB.

The schedule, the inbox and assistants share these [limits](../internal/httpapi/monitoring.go):

- One check at a time, and at least one minute between checks, including after a restart. `POST /api/monitor` returns 429 with `Retry-After` if it comes too soon.
- 60 seconds per check, which stops early on shutdown.
- 20 releases per check, one second apart. The rest wait for later checks, for up to three days after they leave the listing. Releases already read are read again after six hours while they stay on the listing. A revision made after that is not noticed.

[Reading one release](#draft-a-live-amendment) for an amendment does not count towards
these limits. It is a single page that a reviewer asked for. It waits for a running check, and
for three seconds after the last such read.

If PIB answers 429, the check stops and Ripple sends nothing more for 10 minutes,
including single releases. A restart ends that wait. If Ripple cannot store a page or result,
the inbox says the check failed and the service log has the reason. On a completely full
disk the inbox may keep an older status, so read the log if its time stops changing. A release that cannot be fetched is retried
for the same period, and one that cannot be understood is marked for manual reading. PIB lists only the
current day in India, so an empty listing overnight is normal. A release published
after the last check before midnight there can be missed.

See the [live results](monitoring.md) of 13 December 2026.

Every distinct page is kept in the documents directory. PIB pages differ on each
request, so expect about 0.2 MB per read and watch the disk.

## The packaged replay

Replay uses the linked Go evaluator in process. The Linux executable is packaged and hashed separately for the
sandbox contract. No build or test here deploys a service, registers a tool,
calls a paid provider or sends outreach.

## Build and verify

Use a clean checkout, Linux amd64, Docker and Python 3. The first build needs
network access for pinned images, Debian zlib headers, Go modules and npm.
Run from the repository root.

```sh
docker build --platform=linux/amd64 -t ripple:local .
python3 deploy/smoke.py ripple:local
```

The [smoke check](../deploy/smoke.py) uses a loopback-only port, temporary
credentials, a read-only root and an anonymous Docker volume. It checks
health, rejects unauthenticated access, loads the embedded UI and submits a
preview. It compares the snapshot, candidate diff and idempotent run ID after
restart and verifies the packaged evaluator digest. The disposable container
and anonymous volume are released when the test stops it. Use the linked
[CI workflow](../.github/workflows/verify.yml) and the associated PR check
logs to audit browser, race, offline evaluator and container tests.

To export only the [standalone evaluator](evaluator.md) using BuildKit,
run the following commands and retain the digest with the release record.
The digest file checks packaging integrity. Compare it with the independently
recorded release digest before upload. It is not a signature.

```sh
stage=$(mktemp -d)
docker buildx build --platform=linux/amd64 --target artifact --output "type=local,dest=$stage" .
cp schemes/pmjay/scheme.json testdata/rules/old-policy.json testdata/rules/new-policy.json \
   testdata/cases/cases.json internal/evalrun/testdata/tests.json "$stage/"
(cd "$stage" && sha256sum -c ripple-eval.sha256 && ./ripple-eval run &&
  jq -e '.status == "pass" and (.comparison.changes | length) == 200' results.json)
```

## Deploy behind an existing TLS proxy

Use only an approved immutable image digest. The [Compose definition](../deploy/compose.yaml)
expects an existing Traefik Docker network, a `websecure` entrypoint, DNS and a
working `letsencrypt` certificate resolver. No host port is published.
Restrict access to the Docker network and daemon. The health endpoint is public
and contains no tenant data. The router checks `/health` every 15 seconds with a
3-second timeout. Preserve HTTP Basic authorization and unbuffered SSE through
the proxy. Never send reviewer credentials over plain HTTP.

1. Set `RIPPLE_IMAGE` to the approved image including its digest,
   `RIPPLE_HOST` to the hostname, `TRAEFIK_NETWORK` to the existing network
   and `RIPPLE_TENANT` to a stable identifier. Set `RIPPLE_MODE=replay`.
   Use one replica and one volume per tenant. Never reuse the same volume with another tenant.
2. Provision a JSON object mapping individual reviewer IDs to unique random
   passwords of at least 16 bytes in a secret file outside the checkout.
   Set `RIPPLE_REVIEWERS_FILE` to its absolute path. Set `RIPPLE_MCP_TOKENS_FILE`
   to the path of a separate [assistant token map](mcp.md#configure-a-client).
   Use `{}` for no assistant access. Grant read access only
   to the operator and container UID 10001, for example owner 10001 and
   mode 0400 on rootful Docker. File-backed Compose secrets preserve the host
   file's ownership. Adjust for user namespaces. Keep credentials out of build
   arguments, labels, logs and browser assets. Recreate after rotation.
3. Preload the reviewed image on the approved host. Check its full image ID
   against the release record. Validate the resolved configuration and launch.
   Use a stable project name for all subsequent operations.

```sh
docker compose -p ripple -f deploy/compose.yaml config -q
docker compose -p ripple -f deploy/compose.yaml up -d --pull never
curl --fail --silent --show-error "https://$RIPPLE_HOST/health"
```

Check that unauthenticated `/` returns 401. Sign in, refresh the archived
listing, run a preview and check 50 newly eligible, 149 unchanged, one unclear
and zero losing eligibility. Verify the replay indicator and the same run ID
after a controlled restart. Health alone does not verify authentication or
data access. Without tenant configuration the image exposes only health.

Verify the container's `.Image` matches the same ID after startup. Check the certificate directly at the origin with TLS
SNI as well as through public DNS. A proxy can present a valid edge certificate
while the origin still serves a default certificate.

### Promote a verified live release

Keep replay on the base file alone. The [live overlay](../deploy/live.yaml)
changes the mount at `/data` from `state` to `live_state`. The entrypoint
rejects a mode that disagrees with the selected files. Use the same project
name and the same pair of files for every live operation, including backups.

1. Confirm [provider permissions and limits](#provider-boundaries), then
   verify the exact image, evaluator and all five inputs on an isolated
   workspace with public evidence and synthetic cases. Check scheduled PIB
   retrieval, extraction, sandbox output, cleanup and restart. Record each
   result, including any unavailable integrations. The live service starts
   polling PIB immediately. Never run a second public router during staging.
2. Record the current release, drain traffic and [back up](#backup-restore-and-rollback)
   replay. Retain the replay environment file and image. Prepare a separate
   live environment with `RIPPLE_MODE=live`, the verified `RIPPLE_IMAGE`, and
   `OPENCODE_API_KEY_FILE` and `SANDCOVERY_API_KEY_FILE` pointing to separate
   protected files, one raw key each. Follow the reviewer file permissions
   above. Only paths belong in the environment file.
3. Export the live settings and replace the stopped instance.

```sh
docker compose -p ripple -f deploy/compose.yaml -f deploy/live.yaml config -q
docker compose -p ripple -f deploy/compose.yaml -f deploy/live.yaml up -d --pull never --force-recreate
```

4. Verify public health, anonymous denial, reviewer access, live mode,
   capabilities, event streaming and persistence after restart. Check other
   services and confirm sandbox cleanup. If validation fails, stop the live
   instance using both files. Preserve its volume. Restore the recorded
   replay settings and image, then recreate with only the base file and
   recheck the saved replay run. Never use `down -v` for a mode switch.

## Backup, restore and rollback

Drain requests, record the current image and evaluator digests, then stop
the service before copying any files. Capture the entire `/data` volume,
including both databases, any journal files and the document archive.
Protect backups as confidential data. Keep secret backups separate.

```sh
umask 077
docker compose -p ripple -f deploy/compose.yaml stop ripple
backup=$(mktemp -d)
docker compose -p ripple -f deploy/compose.yaml cp -a ripple:/data/. "$backup/"
```

Use a privileged backup operator able to preserve numeric ownership.
Verify the policy database, operations database and documents are present.
Encrypt the snapshot in backup storage and verify its checksum. Start the
existing service again when the snapshot is complete.

For a restore drill use a distinct project, fresh empty volume and isolated
network with proxy routing disabled. Set the saved image digest, reviewer
file and original tenant. Create the stopped service with `docker compose
create`, copy the snapshot back with `docker compose cp -a` into
`ripple:/data/`, and verify ownership by UID/GID 10001. Start only this
instance on its volume. Check the saved run, diff, source digest and holds.
Do not point an older binary at a database migrated by a newer release.

Before upgrading a workspace without scheme manifests, follow the
[upgrade procedure](schemes.md#upgrade-a-workspace-created-before-scheme-manifests).
Finish scheduled or interrupted activations on the original release. Verified
active PM-JAY approvals can reopen with their original evidence and clearances.
Run a fresh preview before approving an unapproved amendment. If verification
fails, restore the matching backup and image.

To roll back, stop the failed deployment, restore the matching pre-upgrade
snapshot to a fresh volume, verify the previous digest and repeat the drill
before switching traffic. Preserve the failed volume for investigation and
reconcile decisions created after the snapshot before resuming work.

## Provider boundaries

Store and load credentials as described in [Credentials](credentials.md).
Check the [readiness report](readiness.md) before any live call.

Keep the deployment in replay until live probes pass. Live probes require
separate account approval, provider eligibility, quota and cost checks.
The [runner](../internal/impact/runner.go) bounds execution to
two minutes, sandbox lifetime to three minutes, cleanup to 20 seconds, each
input and artifact to 8 MiB and output to 64 KiB. It refuses a new run while an
[earlier sandbox is unaccounted for](#when-a-sandbox-is-unaccounted-for). Never
repeat an ambiguous allocation. Review training
settings and disable overages before enabling any eligible inference client.
Use only the archived public evidence and synthetic fixtures.

## Local verification record

The mode checks ran on 12 December 2026 with the built service in a network
namespace that had only loopback. Keys were absent.

| Check | Result |
|---|---|
| No configuration | `/health` returned 200 |
| Workspace without a mode | Refused to start |
| Replay | 50 newly eligible, 149 unchanged, one unclear and none losing eligibility. The same run and result returned after a restart. |
| Live without keys | `/health` returned 200. Extraction, sandbox and translation were listed as unavailable. |
| Live preview and source check | Both returned 503. No replay result appeared. |
| Live on replay data, and the reverse | Refused to start |

[Mode tests](../internal/httpapi/mode_test.go) also cover invalid modes, older
data directories, an unconfirmed sandbox cleanup and keys leaking into replies.

The 12 December 2026 Linux amd64 packaging check used the scoped replay
routes from issue #16. The release build completed with the pinned images.
The [restart check](../deploy/smoke.py) recovered the same 200-case summary,
diff and run ID. Its packaged evaluator SHA-256 was
`a0c145b38b16d02fc92637c6e86827783e977c0d9b78aa28181045e6be6305fd`.
Running the scratch artifact with Docker networking disabled produced a
passing report with SHA-256
`51ba7445c6bf2c10cfc0fab56a4c0b5afdebf63380db02ac28b62ba00d6c7a27`.
Recompute both hashes for each release. Compose configuration validation
passed locally. The TLS proxy and live providers remain deployment checks;
the [deployed-service drill](drill-evidence.md) recorded restart, backup and
isolated restore on 13 December 2026.
