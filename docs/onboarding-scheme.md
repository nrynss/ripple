# Onboard a scheme

Ripple's engine, routes, frontend and providers are scheme-generic. A new
scheme is mostly data files. This guide is the worked example behind
issue #70 (T9.8): the fictional ferry scheme in
[`tests/e2e/testdata/fictional/`](../tests/e2e/testdata/fictional/) was
onboarded with **no edits to shared engine, route, frontend or provider
code**, and driven through the full replay workspace, evaluator and
approval path by [`tests/e2e/extensibility_test.go`](../tests/e2e/extensibility_test.go).

## What is data, what is code

Per scheme, these are **data files** only (paths are named by the manifest,
relative to the repository root):

| File | Contents |
|---|---|
| `scheme.json` | Manifest: id, name, jurisdiction, field types, invariants, `suite_sha256`, file paths, outreach language |
| `files.baseline` | The earlier rule as a policy, quoting `files.evidence` |
| `files.tests` | Reviewed test suite with its fixed evaluation date; its SHA-256 is pinned in the manifest |
| `files.cases` | Synthetic cases only, each marked `"synthetic": true` |
| `files.evidence` | Documents the baseline quotes verbatim |
| `outreach.locales` | One template per language; `en` required, `{{case_id}}` exactly once |

**Adapter code is needed only when** the scheme differs in one of these ways:

- **Source format differs.** The monitor supports two official source
  shapes today: PIB-shaped pages (`monitor.PIB` in
  [`internal/monitor/source.go`](../internal/monitor/source.go) and
  [`internal/monitor/pib.go`](../internal/monitor/pib.go): a listing page
  with `PRID` links and a release page with `PrDateTime` /
  `pibReleaseBody`) and gov.ie Department of Health press pages
  (`monitor.Irish` in
  [`internal/monitor/ireland.go`](../internal/monitor/ireland.go)). A
  publisher with a different listing/document shape needs a new
  `monitor.Source` and a recording transport.
- **Drafting instructions differ beyond programme/topic/recorded pin.**
  The adapter's `Instructions` supplies the programme name, the topic
  sentence, and for a historical recording the location suffix and date
  pinned by source digest. Fields and baseline always come from the
  scheme's own manifest and baseline policy.
- **Reviewer guidance is wanted.** An adapter may implement the optional
  `GuidanceAdapter` (see Ireland); without it the case detail shows no
  guidance panel.

Live drafting still supports one amendment shape — keep the earlier rule
and add `age_on_date` limits citing clause `expansion` (see
[schemes.md](schemes.md#register-a-scheme)); anything else needs changes
to the drafting checks regardless of scheme.

## Steps

1. **Author the bundle.** Write the data files above for the new scheme.
   Use different facts and threshold than existing schemes where the real
   programme differs; `date_of_birth` (type `date`) is what unlocks
   `age_on_date` in rules.
2. **Review the suite independently, then pin it.** Someone who did not
   write the rule reviews `tests.json`, then record the digest:
   `sha256sum tests.json` into `suite_sha256` in the manifest. Loading
   refuses any suite whose digest differs.
3. **Write an adapter only if needed** (above), following
   [`internal/scheme/pmjay.go`](../internal/scheme/pmjay.go). For a
   PIB-shaped source, a test-only adapter can serve a recorded listing and
   release through a plain `http.RoundTripper` — the fictional ferry
   adapter in `extensibility_test.go` does exactly this, including the
   "before the published instant the listing is empty" gate.
4. **Register it** (production schemes only): add the scheme to
   `scheme.Builtin` and embed its new files in
   [`fixtures.go`](../fixtures.go). The fictional test bundle deliberately
   skips this step: it is loaded from disk by the test and never compiled
   into the production binary.
5. **Run the tests** (exact commands from the repository root):

   ```sh
   # Third-scheme extensibility proofs (fictional replay, refusals, staged binary):
   go test -run TestExtensibility ./tests/e2e -v
   # Evaluator + scheme loading, including both 200-case answer joins:
   go test ./internal/evalrun ./internal/scheme
   # Both registered schemes through one standalone evaluator binary:
   go test -run TestBothCountriesSameEvaluatorBinary ./tests/e2e -v
   ```

   In the replay test the impact summary joins each ferry case by group
   only (`impact.CaseRow` carries no verdicts); the full old/new/group
   pinning for every ferry case is the staged-binary test, and the
   second command above pins old/new for both 200-case registered
   schemes. CI's generic `go test -race ./...` step already executes the
   extensibility tests; the standalone-evaluator step additionally stages
   PM-JAY and Ireland through the binary (see below). To stage any scheme's
   canonical inputs by hand, as CI does:

   ```sh
   stage=$(mktemp -d)
   CGO_ENABLED=0 go build -trimpath -o "$stage/ripple-eval" ./cmd/ripple-eval
   cp <scheme.json> <old-policy.json> <new-policy.json> <tests.json> <cases.json> "$stage"
   (cd "$stage" && ./ripple-eval run && jq -e '.status == "pass"' results.json && sha256sum results.json)
   ```

6. **Report the staging hash.** Record the staged `results.json` SHA-256
   in the pull request, as evidence the scheme passes the unchanged
   evaluator.

## What this change touched (issue #70)

Files changed, all test-only or documentation except CI staging:

| File | Kind |
|---|---|
| `tests/e2e/testdata/fictional/*` (manifest, old/new policy, tests, cases, answers, baseline evidence, PIB-shaped listing/release fixtures, outreach template) | New fictional bundle (data) |
| `tests/e2e/extensibility_test.go` | Test adapter + replay/refusal/staged-binary tests |
| `internal/scheme/scheme_test.go` | Added `TestPMJAYMatchesAnswers` (200-case join; Ireland's already existed) |
| `.github/workflows/verify.yml` | Standalone evaluator step also stages Ireland |
| `docs/onboarding-scheme.md`, one cross-link in `docs/schemes.md` | This guide |

Zero edits to `internal/policy`, `internal/evalrun` (non-test),
`internal/monitor`, `internal/httpapi` (non-test), `internal/agent`,
`internal/impact`, `internal/discovery`, `internal/mcp`,
`internal/history`, `internal/scheme` (non-test), `internal/app`, `web/`,
`cmd/`, `schemes/pmjay`, `schemes/ireland`, or the PM-JAY test data.

Staged evaluator output hashes (`results.json` SHA-256, computed
2026-12-13 on base `1394cda` by running the standalone binary over each
scheme's canonical inputs):

| Scheme | Evaluation date | `results.json` SHA-256 |
|---|---|---|
| PM-JAY (`pmjay`, 200 changes: 50 newly eligible / 149 unchanged / 1 unclear) | 2024-10-29 | `ce477416af9bc2ad58679c242dfe200ac48a2d3b331bea48010896c36540364b` |
| Ireland (`ireland`, 200 changes: 98 / 100 / 2) | 2023-08-11 | `38c70d36377c939abc20b9845d5d60fac6f2276c457cdf10bf19b6a5508bda7c` |
| Ferry, fictional (`ferry`, 24 changes: 8 / 13 / 3) | 2026-01-01 | `cacd9bdae0d2cec62daed44bc2ed6f466347483bf7a7087c7e3531aa29cbc9ac` |

## Honest limits

- The ferry bundle is **test-only**: it is not in `scheme.Builtin`, not
  embedded by `fixtures.go`, and not served by any deployment. It proves
  onboarding mechanics, not a real publisher integration.
- The frontend needed no changes because it is already generic: the
  scheme selector renders whatever `/api/workspace` lists in `schemes`.
  A newly *registered* scheme appears there automatically; an unregistered
  test bundle does not.
- Live providers are unchanged. The ferry adapter reuses the supported
  PIB source shape; a scheme on a new publisher shape still needs a new
  monitor source (step 3), which is the one genuinely code-bearing case.
- Live drafting remains limited to "keep the baseline, add age limits"
  amendments. A scheme whose real amendment needs other facts needs
  drafting-check changes, not just data files.
