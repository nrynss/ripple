# Sandcovery evidence, 12 December 2026

Recorded for [T8.5](https://github.com/nrynss/ripple/issues/52). Two sandboxes
were created, using synthetic cases and public policy text only. Both ended, and a
separate listing afterwards showed none running. Sandbox IDs are shortened.
No snapshot was taken or restored. Times are UTC.

## One evaluation

The [runner](../internal/impact/runner.go) staged the Linux evaluator and four
pinned files, ran `./ripple-eval run` once and collected `results.json`. The same
executable had already run on the same bytes on the development machine.

| Check | Result |
|---|---|
| Requests | One create and one execution |
| Verdicts | All 200 match the offline run |
| Comparison | 50 newly eligible, 149 unchanged, one unclear, none losing eligibility |
| Result SHA-256, live and offline | `51ba7445c6bf2c10cfc0fab56a4c0b5afdebf63380db02ac28b62ba00d6c7a27` |
| Elapsed | 67.3 s in total, including 39.5 s to create and 3.1 s to destroy |
| Usage | 2 vCPU and 4 GB on Amazon EC2 for 61 s. Estimated list price $0.0006. |
| Provider record, `sbx_…7b1614` | Created 19:16:09, destroyed 19:17:15, `end_reason` is `destroyed` |
| Local record | Run `verified`, cleanup `destroyed` |

| Staged file | SHA-256 |
|---|---|
| `ripple-eval` | `d8e96759fd8415f8ac6225b26830162a0b027c85ce9dc7d1b3fdb03f78c2360f` |
| `old-policy.json` | `4b70d780c727cdbf4e896c60fa1205dff43a52658dea0eaf3551a3906c79ad81` |
| `new-policy.json` | `370004c22c4ba741322ae709b2dec8564f349e1d966fb2414d97784f32c292c2` |
| `tests.json` | `54f4ca7329b24f222e2e7bea3891a164482e25ab6f83f771da0245c5c8d0ac35` |
| `cases.json` | `e3c73da415b4cf2842d64c7271ff4497c7dfaf621a0eb8a13faff1e44b711cc7` |

## Lost create reply

Sandcovery created a second sandbox, and the test discarded its reply before the
runner saw it. Nothing asked Sandcovery to destroy it.

| Check | Result |
|---|---|
| After the lost reply | Sandcovery listed the sandbox as running. Ripple had no ID and refused another run. |
| Provider record, `sbx_…955405` | Due to expire 19:20:26.5, ended 19:20:27.1, `end_reason` is `expired` |
| Ripple | Unblocked 241 s after the loss, once the list showed nothing running |
| Requests | One create and no execution |
| Usage | 2 vCPU and 4 GB on Amazon EC2 for 177 s. Estimated list price $0.0019. |

This agrees with Sandcovery's [teardown guarantee](https://www.sandcovery.com/llms-full.txt):
it records each sandbox before starting it and ends it at its lifetime, even if
the client lost the reply. It is one observation on one of its providers, so
Ripple still requires the listing and does not rely on elapsed time alone.

[Offline tests](../internal/impact/sandcovery_test.go) cover cancelled and lost
create and execute replies, and a failed destroy. None causes a second create or
execution.

## Repeat it

This creates two billable sandboxes and takes about six minutes. Check
[readiness](credentials.md#check-readiness) first. Without
`RIPPLE_LIVE_SANDCOVERY=1` both tests are skipped.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -o /tmp/ripple-eval ./cmd/ripple-eval
RIPPLE_LIVE_SANDCOVERY=1 RIPPLE_EVALUATOR=/tmp/ripple-eval \
RIPPLE_EVALUATOR_SHA256=$(sha256sum /tmp/ripple-eval | cut -d' ' -f1) \
python3 scripts/credentials.py run SANDCOVERY_API_KEY -- \
  go test -count=1 -timeout 10m -run '^TestLive' -v ./internal/impact
```
