# Add a welfare scheme

Ripple reviews one amendment to one scheme at a time. The rule engine, the policy
history and the approval steps are shared. Everything specific to a scheme is in
its manifest, its data files and a small source adapter.

[AB PM-JAY](../schemes/pmjay/scheme.json) and
[Ireland GP Visit Card (children)](../schemes/ireland/scheme.json) are the
registered schemes. Choosing between schemes in one workspace is still
[planned](https://github.com/nrynss/ripple/issues/68); a workspace serves one
scheme at a time.

## Files

The manifest lists every other file by its path from the repository root.

| File | Contents |
|---|---|
| `schemes/<id>/scheme.json` | The manifest |
| `files.baseline` | The earlier rule, as a [policy](evaluator.md#inputs) |
| `files.tests` | The reviewed test suite and its fixed evaluation date |
| `files.cases` | Synthetic cases only |
| `files.evidence` | The documents that the earlier rule quotes |
| `outreach.locales` | One template per language. `en` is required. Include `{{case_id}}` exactly once in each template. No other slots are supported. |

## Manifest

| Key | Meaning |
|---|---|
| `schema` | Layout version. This build reads version 1 only. |
| `id` | Stable, lowercase and unique. It names the policy history branches, so never reuse or change it. |
| `version` | The version of this scheme's contract |
| `name`, `jurisdiction` | Display name and two-letter country code |
| `fields` | Every fact on a case: `boolean`, `integer`, `string` or `date`. A `required` fact is never missing. Both policies must declare exactly these fields. |
| `invariants` | Checks on generated facts. `preserves_coverage` requires that people with the `given` facts stay covered, whatever else is true. |
| `suite_sha256` | Digest of the reviewed test suite |
| `outreach.language` | Language of drafts: `en` or `ml` |

The manifest holds only names, types, values and paths. Unknown keys, operations
and layout versions are refused, so it cannot carry code or expressions. A
`date_of_birth` field also gives rules `age_on_date`.

## Register a scheme

1. Write the files above. Get the test suite reviewed by someone who did not write
   the rule, then record its digest with `sha256sum`.
2. Write an `Adapter`, as in [pmjay.go](../internal/scheme/pmjay.go). It supplies
   the drafting instructions, the recorded release for replay, and the
   official `Source` the monitor polls.
3. Add the scheme to `Builtin` in the same file, and its files to
   [fixtures.go](../fixtures.go).
4. Run `go test ./internal/scheme ./internal/evalrun`.

Loading fails if any part disagrees with the manifest, such as a changed test
suite, a case that is not marked synthetic or a quotation missing from the evidence.
The registry refuses a missing or duplicate ID.

Live drafting supports one kind of amendment: it keeps an earlier rule and
adds age limits. The earlier rule may be a single predicate or a composite
logical tree whose predicates all cite clause `baseline`; an amendment copies
that tree verbatim and clause `expansion` cites the added age limits. A
scheme adapter may also acknowledge an exclusion the release states about a
population the earlier rule already covers, by declaring a phrase that must
occur in the exclusion's own terminator-delimited sentence (shortened forms
such as Dr. excepted); an exclusion in any other such sentence still refuses
drafting. Other shapes need changes to
[the drafting checks](../internal/agent/extract.go). The official source
reader handles Press Information Bureau releases and Irish Department of
Health releases on gov.ie (see [monitoring-ireland](monitoring-ireland.md)).

## What a run proves

The evaluator receives the manifest with the policies, tests and cases. Its report
names the scheme and version, and holds the digest of every input. Approval checks
the same scheme, manifest and test suite again, so a run for one scheme cannot
approve another.

The evaluator's [test](../internal/evalrun/scheme_test.go) runs a fictional ferry
discount with different facts and a different threshold. It uses no code specific
to that scheme.

## Upgrade a workspace created before scheme manifests

Stop the service and back up the whole data directory, including policy history,
the operations database and archived documents. Test on a restored copy with the
same tenant and mode. Finish any scheduled or interrupted activation on the old
release first. An unapproved four-input preview needs a fresh run before approval.

For an already active PM-JAY amendment, Ripple checks the archived four-input
report against its original binding, the human approval and the active commit.
The first scheme-aware PM-JAY manifest must reproduce the same inputs, traces
and verdicts in the old report format. The stored approval, original evaluator
hash, decisions, evidence and clearance audit remain intact. This compatibility
path cannot authorize another approval or transfer one to another scheme.

Check the active run, counts and a previously cleared case after restart. If
verification fails, keep the workspace offline and restore the backup with its
matching service and evaluator. Never edit stored digests to force an upgrade.
