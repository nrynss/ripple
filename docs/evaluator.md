# Offline senior expansion evaluation

Run one isolated workload per directory. The evaluator reads four fixed filenames
from its current directory, removes any stale results.json and publishes the new
file through a same-directory atomic rename. No service, clock, keys or network
are needed at runtime.

## Reproduce the demonstration

From the repository root on Linux amd64, run

```sh
stage=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$stage/ripple-eval" ./cmd/ripple-eval
cp testdata/rules/old-policy.json testdata/rules/new-policy.json \
   testdata/cases/cases.json internal/evalrun/testdata/tests.json "$stage/"
(
  cd "$stage" || exit 1
  ./ripple-eval run && sha256sum results.json > first.sha256 &&
  ./ripple-eval run && sha256sum -c first.sha256
)
```

The Go 1.27.5 Linux amd64 build measured 4,875,886 bytes, below Keel's
8 MiB (8,388,608 bytes) default per input. Measure each release binary
again before upload. The demonstration reports 50 newly eligible,
149 unchanged, one unclear and zero losing eligibility.

## Inputs

Each file must contain a single UTF-8 JSON document of at most 8 MiB. The
[policy parser](../internal/policy/schema.go) imposes a further 1 MiB limit
per policy. The runner rejects ambiguous keys and unsupported properties.

| File | Contents |
|---|---|
| [old-policy.json](../testdata/rules/old-policy.json) | Established baseline with cited evidence |
| [new-policy.json](../testdata/rules/new-policy.json) | Proposed expansion on the same evaluation date |
| [tests.json](../internal/evalrun/testdata/tests.json) | ISO evaluation_date and 1–512 independent checks |
| [cases.json](../testdata/cases/cases.json) | Array of 1–4096 synthetic case records in comparison order |

Each case has a unique string ID in `id`, `synthetic: true`, a boolean
`previously_eligible` and a civil date `date_of_birth` in YYYY-MM-DD form.
A null or omitted birth date represents missing information. Each check
contains the same fields plus expected `old` and `new` verdicts from
`eligible`, `ineligible` and `unknown`. The eight historical checks come
from SYN-001 through SYN-008 and the [independent key](../testdata/cases/answers.json).
The host must pin this trusted suite separately from proposed rule changes.
Only synthetic records belong in this preview.

Both policies must be effective on the supplied date. The runner limits
the total number of retained trace steps to 20,000. It checks preservation
of prior coverage with one missing birthday and 256 generated birthdays
using seed 20241029, then runs the supplied checks. Only passing policies
proceed to comparison. A loss of prior coverage in the supplied caseload
also rejects the run and suppresses the comparison.

## Result contract

| Exit | Meaning |
|---|---|
| 0 | Read results.json for the completed policy verdict, including rejections |
| 1 | Invalid transport, missing file, invalid suite or cases, or failed report publication |
| 2 | Invalid command usage |

For `run`, require exit zero and a complete report. A successful report has
`status`, `validation` and `tests` all set to `pass`, with `evaluation_date`,
`input_sha256` mapping filenames to lowercase hashes of exact file bytes,
and `comparison` containing group counts, case IDs and both verdict traces.
On `status: fail`, block approval. Inspect `reason` and any generated
`counterexample`. A validation failure sets `tests` to `skipped`. No rejected
report contains a comparison. Ignore artifacts on nonzero exit.

The service can run the same checks in memory with
`evalrun.Run(evalrun.Inputs{...})`. The map keys are returned by
`evalrun.InputNames()`. The compact JSON encoding of the resulting
`evalrun.Report` is the exact output of the CLI, without a final newline.
