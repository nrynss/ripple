# Deployed restart, backup and restore drill

Verified on 13 December 2026 for [#60](https://github.com/nrynss/ripple/issues/60).
The [local drill](../deploy/drill.py) exercises interruption, backup and
isolated restore against a locally built image. The hosted drill
exercised restart, backup and isolated restore against the public replay at
the [hosted workspace](hosting.md), following
[operations](operations.md#backup-restore-and-rollback).

Serving safety: the hosted service was never recreated, never had its
volume overwritten, and no `down -v` was run. The only serving-affecting
operations were a `docker restart` and one brief `stop` -> copy -> `start`
for a consistent snapshot, each followed immediately by authenticated
verification. Restores happened only in isolated drill containers on
fresh volumes. No preview was created on serving; one preview was created
only on the isolated restored instance. Secret values were never printed:
workstation SSH used the keyring helper, and host-side scripts read secret
files in memory and printed only statuses, hashes and counts. The tenant
value was copied host-side for the drill container and is not recorded here.

## Local packaged drill

The updated drill ran on 13 December 2026 against the local
`ripple:drill60-review` image. Repeat with
`python3 deploy/drill.py <local-image>` on a local Docker daemon. Each run
generates its own random container names, volumes and ownership label.
Cleanup selects resources by that label, checks volume names, then verifies
that no labelled resources remain. The drill never pre-cleans older runs.

| Item | Recorded value |
|---|---|
| Linux amd64 image ID | `sha256:708d6d9a5fd4996d922c46e375181a1e64804809d80211e40a24f0ec3386838c` |
| Packaged evaluator SHA-256 | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605` |

The drill uses `--cpus=0.1` to give Docker time to interrupt a short replay
preview. Docker binds the temporary services to loopback. All approvals
and decisions below belong to disposable synthetic data.

| Phase | Result | Seconds |
|---|---|---:|
| Start, anonymous 401, health, MCP tool listing, completed preview | 50 newly eligible, 149 unchanged, 1 unclear, 0 losing eligibility | 1.498 |
| Pause, kill and start | Interrupted on attempt 1. Reusing the key returned the same run and identical snapshot bytes. A fresh key completed. | 2.354 |
| Approve the recovery run, capture a stopped checkpoint and restart | Active approval, 200 cases and 51 holds. Review and impact response bytes matched after restart. | 2.807 |
| Stop source and copy `/data` | 6 files, 887,102 bytes | 0.451 |
| Restore into a fresh volume, compare files and start | Identical manifest, logical state, snapshot, diff, impact and review | 2.480 |
| Remove this run's containers and volumes | Cleanup confirmed | 0.625 |

The active commit was `1726316c0e192d1f98a4024e2a1c472b8b8f257d`.
The drill joined the active policy to its approval, activation intent,
verified recovery run and manifest. The checkpoint before restart, backup
after restart and isolated restore had matching counts and row hashes.
They contained 1 active approval, 1 activation intent, 400 decisions
(200 baseline and 200 updated), 200 case impacts, 51 open holds, 2 runs,
2 manifests, 3 jobs and 3 preview owners.

| SHA-256 for this run | Digest |
|---|---|
| Initial preview snapshot | `068d9af2bfed5b853a9ba56f02b65488f2e6037cd30f5dabad5998270f746784` |
| Diff | `cff8240927d33f3b09f5cd734d1a9ded9c728d5cbb5a37e8dd11bb4f1af9b269` |
| Approval, intent, active pointer, manifests, decisions and case impact rows | `8ffb23e8e70bf4bea6962de9860320935cd6a6d79cb58a25cf388f131154cb18` |
| Sorted backup manifest | `15456ab2b4356c79251e0bc51126b89878a215f2784fa320305c860af1923b6a` |

## Hosted drill

Preflight (13:57–13:58 UTC) found the serving container `ripple-ripple-1`
in Compose project `ripple`, started at 05:35:55Z (after the restart
recorded in [hosting](hosting.md), with the same image digest):

| Item | Verified value |
|---|---|
| Linux amd64 image | `sha256:5ad787fcbd067813a0861e4444f2f2ad37912bcf06a918a024289e5206b0f923` |
| Packaged evaluator SHA-256 | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605` |
| Effective mode | `RIPPLE_MODE=replay`, secret mode `replay`, data dir `/data`, user 10001, read-only root |
| Storage | Volume `ripple_state` at `/data`; reviewer and assistant-token files mounted read-only |

This is the [#54](hosting.md#release-and-recovery) release digest, unchanged.
The drill did not redeploy it. No provider keys are deployed on the hosted
replay. Eight other containers were fingerprinted by name, ID, start time
and status; that fingerprint was identical before the drill, after the
restart, and at final cleanup (excluding the Ripple container itself,
which the drill intentionally restarted).

Authenticated host-side reads (workspace, review, diff, impact and the
latest run snapshot) were taken before, compared after each phase, and
taken again at the end. Pre-state hashes:

| Payload | SHA-256 |
|---|---|
| Workspace | `e993dcf0b08a32135eb302b92cc30c051396228e7f38e515ea79c37bfd5a1d15` |
| Diff | `5e5bea216ca56182673e1ed1d11eb22e18342107ce9b4a2457cac9a34ae75adc` |
| Impact | `e7cdc806b6c525f7235987d789b99103b6dad84e60ff29a609334c753bf9d01d` |
| Review | `57d4d22f2264aa1cb5cc7a768b51f13242c80fa86096242630c608102eef5a15` |
| Latest snapshot | `d0177efdb8b102841aacf89d34d1b1e952a892f9a6d4b004c081cec289a19719` |

The snapshot hash is the same value recorded publicly in
[hosting](hosting.md#external-checks). Review pointer: status `pending`,
candidate commit `cd8dabeae22440ee01ee01388c2d05119d91cf85`, base commit
`80aee8b2598875ea069802c0f678508b2ba53118`, branch
`candidate/pmjay/2024-10-29-c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826`.
Impact counts were 50 / 149 / 1 / 0 over 200 cases. Anonymous root
returned 401 and public `/health` returned 200.

| Step | Result |
|---|---|
| Restart serving at 13:58:34Z | Healthy on the second 1-second poll; same container ID and image; all host-side hashes equal; public health 200 |
| Backup serving volume at 13:59:04Z | Stop 440 ms, copy 223 ms, manifest 84 ms, start-to-healthy 1,701 ms; stop window 2,448 ms; serving restarted as the same container and all hashes again equal |
| Isolated restore at 13:59:54Z | Fresh drill volume, same image digest, loopback-only port; copy-in 190 ms, copy-out verify 112 ms, ownership/start/healthy 1,873 ms (2,175 ms total); byte-identical to backup |
| Restored-instance checks | All host-side hashes equal to pre-state; anonymous 401; one new isolated preview returned 202, re-posting its key returned the same run, and it reached `done` in 0.22 s with the same counts |
| Rollback second restore at 14:00:43Z | Drill container and volume removed, then recreated from the same backup and digest (2,723 ms total); byte-identical again and all hashes equal. Serving traffic was never switched |
| Cleanup at 14:01:02Z | Drill container, drill volume, host backup directory, secret copies, manifest and logical-count copy removed; no drill names or temp directories remained and the loopback port was free. Final serving reads equal to pre-state and public health 200 at 14:01:09Z |

Backup manifest: 6 files totalling 628,312 bytes (`operations.sqlite`,
`policy.doltlite`, its lock file, and `documents/` with 3 files), sorted
manifest SHA-256
`aa25586da73123c7e9b8168178a2b580085d1d0b0203091dcb9f9c383ab6b902`,
recomputed host-side from the backup copies and matched.

Logical counts from the hosted backup database: `runs` 3 (all
`verified`), `run_manifests` 3, `jobs` 3 (all `done`), `preview_owners` 3,
`decisions` 0, `approvals` 0, `monitored_documents` 1, `outreach_drafts` 0,
`extractions` 0, `active_policies` 0, `activation_intents` 0. On the serving replay
there is no `case_impacts` table because no approval has been applied.
Preservation is therefore proven by unchanged counts, unchanged API
hashes, and byte-identical restore, not by non-zero decision counts.

## Private Hetzner staging check

From 14:21:03 to 14:21:18 UTC on 13 December 2026, a separate candidate
built from `62cbcea` ran on the host with a fresh volume. The public
replay stayed on the #54 image, which predates the Faceabot translation
adapter exercised in [#59](live-workflow.md). The untagged candidate
matched the local drill image. The service and evaluator hashes matched
on the workstation and on Hetzner.

| Artifact | SHA-256 |
|---|---|
| Candidate image | `708d6d9a5fd4996d922c46e375181a1e64804809d80211e40a24f0ec3386838c` |
| Service | `f9651808a7369c6a63a9a3806c1c60c64ebd89812c8ca309e090e8258a206139` |
| Evaluator | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605` |

The service binary contained `subq-savant`, `NewSandcoveryProvider`,
`VerifyRelease`, `faceabot-translate` and `TranslateTemplate`. The candidate
used `RIPPLE_MODE=live`, `RIPPLE_SECRET_MODE=live` and
`RIPPLE_POLL_INTERVAL=0` with disposable credentials and dummy provider
values. Docker networking was disabled, Traefik routing was disabled and
no ports were published. This check covers configuration and startup only.
It used no genuine provider keys and made no provider calls. The
[live workflow evidence](live-workflow.md) records provider execution separately.

Inside the container, anonymous access to `/api/workspace` returned 401.
Authenticated access returned 200 with no configuration gaps, and MCP
listed nine tools. The switch from PM-JAY to Ireland persisted across
a restart. The candidate returned to health in 0.56 seconds.

Cleanup removed the candidate container, image, volume and temporary secret
files. All nine pre-existing containers retained their IDs, images, start
timestamps and running state. Public health remained OK.

## Sandbox accounting, rollback and deviations

The hosted and local backup drills both ran in replay mode. The linked
evaluator ran in process and created no external sandbox. The hosted database records a
sandbox ID for each of its 3 runs, each with cleanup status `destroyed`
and none pending, so no sandbox is unaccounted for. This is distinct from
the live sandbox evidence recorded for [#59](https://github.com/nrynss/ripple/issues/59).

Rollback as executed: from the release directory on the host, stop the
service with the single deployed Compose file, copy `/data` and its
manifest, start the same Compose file with `--pull never`, and verify.
For the isolated instance the same shape was executed twice: create a
stopped container from the recorded image digest, copy the backup in,
verify byte identity against the manifest, restore ownership to
10001:10001 with a one-off helper container, start, and verify the API
hashes. A serving rollback would use the pre-drill backup and digest with
a fresh volume and verify before any traffic switch; no traffic switch
was performed or needed. Per the canonical procedure in
[operations.md](operations.md#backup-restore-and-rollback), the failed
volume would be preserved for investigation and decisions created after
the snapshot reconciled before resuming work.

Deviations and limits, recorded rather than smoothed over:

- The kill/interrupt phase is proven only locally. On the live service
  only the permitted graceful restart and stop/start were performed.
- The hosted latest snapshot carries no scheme value (both snapshot
  endpoints agree and the hash matches the #54 record). It pre-dates this
  drill; it is not drift introduced here.
- The hosted image is the #54 release (build source recorded in
  [hosting](hosting.md#release-and-recovery)); the local image was built
  from this later checkout. The drill verified the deployed digest in
  place and did not redeploy.
- The hosted replay has no approvals. The local drill verifies preservation
  of populated approvals, decisions and holds without changing hosted data.

No unexplained drift was found: image and evaluator digests, payload
hashes, database counts, backup manifest, the other-containers
fingerprint and final cleanup listings all matched across the drill.
