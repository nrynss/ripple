# Add a welfare scheme

Ripple reviews one amendment to one scheme at a time. The rule engine, the policy
history and the approval steps are shared. Everything specific to a scheme is in
its manifest, its data files and a small source adapter.

[AB PM-JAY](../schemes/pmjay/scheme.json) and
[Ireland GP Visit Card (children)](../schemes/ireland/scheme.json) are the
registered schemes. A workspace serves one active scheme at a time, and
reviewers switch it at runtime; see below.

## Choose a scheme in a workspace

The app registers every scheme in `scheme.Builtin` and starts on PM-JAY,
stored as the active scheme in the operations database (`workspace_scheme`).
`POST /api/scheme` with `{"scheme":"<id>"}` switches the active scheme for
the whole workspace; the web header selector calls it, the choice survives
restarts, and the URL carries `?scheme=` so a reload restores it. A stored
scheme a later build no longer registers falls back to the configured
default, which is then overwritten — removing a scheme cannot strand the
workspace. The workspace response reports the active `scheme`, `name`,
`jurisdiction` and `evaluation_date`, plus the full `schemes` list in ID
order.

State is built once per scheme and retained in the process: its monitor,
extractor, translator, amendment candidate, archive view and gaps. Only the
active scheme polls its source or watches for extractions; switching stops
the old scheme's poller and extraction context and starts the new one's.
Work already running keeps the state it started with — a preview finishes
against its own rows, and an extraction cut short ends interrupted with its
saved draft retained for switch-back. There is no dual-live polling.

Every `/api/*` request is bound to the scheme active at its entry. Clients
may pin it with `?scheme=`; a request naming any other scheme is refused
with `409 scheme mismatch: this workspace is serving <id>`, even when run
and case IDs overlap. Storage is scoped the same way: `preview_owners` and
`extractions` carry a `scheme` column (unique keys include it; workspace
databases from before scheme selection were migrated with scheme `pmjay`,
the only scheme such a workspace served), and runs, cases, approvals and
outreach drafts are reachable only through a run owned under the active
scheme. The monitor inbox shows only documents canonical for the active
scheme's source. Checks, pending IDs and archived documents are scoped by
mode and source before applying the inbox limit. The existing mode keys
belong to PIB, the only source served by earlier workspaces. Other sources
use the mode and listing URL. The public mode label stays unchanged.

Assistant (MCP) tools resolve the active scheme on each call and label
every result with it: `{"mode":…,"scheme":…,"result":…}`.
`list_monitored_schemes` returns, sorted, the schemes with a retained
amendment in this workspace. Cross-scheme run IDs are refused exactly as
cross-reviewer ones are.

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
   official `Source` the monitor polls. An adapter may also implement the
   optional `GuidanceAdapter`: scheme-owned reviewer guidance (why a family
   needs registration help, or why an existing card continues) shown on the
   case detail. Schemes without it, PM-JAY today, show no guidance panel.
3. Add the scheme to `Builtin` in the same file, and its files to
   [fixtures.go](../fixtures.go).
4. Run `go test ./internal/scheme ./internal/evalrun`.

A worked third-scheme proof — a fictional ferry scheme onboarded with data
files and a test-only adapter, with no shared-code edits — is in
[onboarding-scheme](onboarding-scheme.md).

Loading fails if any part disagrees with the manifest, such as a changed test
suite, a case that is not marked synthetic or a quotation missing from the evidence.
The registry refuses a missing or duplicate ID.

Live drafting supports one kind of amendment: it keeps an earlier rule and
adds age limits. The earlier rule may be a single predicate or a composite
logical tree whose predicates all cite clause `baseline`; an amendment copies
that tree verbatim and clause `expansion` cites the added age limits. Live sources
receive the full exclusion check. For a historical recording, the adapter
can specify one exact sentence about a population the baseline already
covers. Only that source digest can skip that sentence once in the global
exclusion scan. The citation and condition checks still use the full text.
Other shapes need changes to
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
