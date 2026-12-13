# Deployed restart, backup and restore drill

Verified on 13 December 2026 for [#60](https://github.com/nrynss/ripple/issues/60).
The [local drill](../deploy/drill.py) exercises interruption, backup and
isolated restore against a locally built image. The hosted drill then
exercised restart, backup and isolated restore against the live replay at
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

Built locally from this checkout (source `1cdeec2`, no service code
changes; this branch was later rebased onto current main and the local
drill re-run successfully there — per-run hashes differ, the within-run
comparisons below are the evidence):

| Item | Recorded value |
|---|---|
| Linux amd64 image ID | `sha256:36bc9c9d1559ed11d44fa9bd8472db1c9f4fe44310e0b607977cccc1f2f70461` |
| Packaged evaluator SHA-256 | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605` |

The packaged smoke check passed against the same image. Six consecutive
successful drill runs took about 7 seconds each. The table below is the
final recorded run; its hashes and candidate commit are specific to that
fresh synthetic volume, so they are evidence of the within-run
comparisons, not reusable constants.

Replay previews finish in tens of milliseconds unthrottled, so the drill
containers run with `--cpus=0.1`. That widens the in-flight window so the
pause/kill lands reproducibly; it does not change the image or data.

| Phase | Result | Seconds |
|---|---|---:|
| 1. Start, anonymous 401, health, MCP `explain_case`, preview to done | 50 newly eligible, 149 unchanged, 1 unclear, 0 losing eligibility | 1.515 |
| 2. Interrupt (pause, kill, start), same key returns same run, new preview recovers | Interrupted on attempt 1 of 5; snapshot stayed `interrupted` on re-post | 1.686 |
| 3. Stop source, copy `/data`, sorted manifest | 6 files, 1,539,875 bytes | 0.262 |
| 4. Restore to fresh isolated volume, byte-compare, start, compare APIs | Byte-identical; snapshot, diff, impact and review pointer all equal | 2.003 |
| 5. Remove containers and volumes, verify listings contain no drill names | Clean | 0.544 |

Final recorded local hashes: snapshot
`302d81ec4b9ddf0cb3d7e82ecdfc396af6c92fe827eb83bc5a058652826012c9`,
diff `db2c6baa5dd93b8d295f8144bb3a46353183cd973ac95c60a3e8e52ad2873fb2`,
backup manifest (SHA-256 of the sorted `hash  path` lines)
`b5fd5b2368904bc37a2943be8eaa69bf3917b4e79774c4c5b77e0f51922c66fb`.
Review pointer: status `pending`, branch
`candidate/pmjay/2024-10-29-c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826`.

Logical counts read from the backup copy of `operations.sqlite` and from
the restored copy-out were identical: `runs` 2, `decisions` 0, `approvals` 0,
`preview_owners` 3, `jobs` 3, `run_manifests` 2, `monitored_documents` 1,
`outreach_drafts` 0, `extractions` 0. There is no `case_impacts` table
before an approval is applied, so open holds are recorded as not
applicable rather than zero. Backup top level: `operations.sqlite`,
`policy.doltlite`, its lock file, and `documents/` with 3 sealed files.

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
`extractions` 0, `active_policies` 0, `activation_intents` 0. As locally,
there is no `case_impacts` table because no approval has been applied.
Preservation is therefore proven by unchanged counts, unchanged API
hashes, and byte-identical restore, not by non-zero decision counts.

## Sandbox accounting, rollback and deviations

Hosted and local drills both ran replay. The linked evaluator runs in
process; no external sandbox was created. The hosted database records a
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
- No approval has been applied on either history, so decisions, approvals
  and open holds are zero or not applicable as recorded above.

No unexplained drift was found: image and evaluator digests, payload
hashes, database counts, backup manifest, the other-containers
fingerprint and final cleanup listings all matched across the drill.
