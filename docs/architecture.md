# Architecture

Ripple is one deployed build serving one welfare scheme at a time. The rule
engine, policy history, approval steps and assistant tools are shared; a
scheme's manifest, data files and (only for a new source format) a small
adapter are per-scheme. This page is the map used by the README pitch, the
slides and the submission package. Final captioned media is produced under
issue #61 to the shared storyboard in
[submission.md](submission.md#storyboard target-chapters); timestamps there
are targets until that video lands.

## Diagram

```mermaid
flowchart TD
    subgraph Sources["Official sources"]
        PIB["PIB release<br/>(monitor.PIB)"]
        GOVIE["gov.ie Department of Health<br/>(monitor.Irish)"]
    end
    subgraph Engine["One shared engine (one deployed build)"]
        MON["Monitor archive<br/>cited bytes + digests"]
        EXT["Agent extraction (SubQ Savant)<br/>draft then independent review"]
        HIST["Policy history (DoltLite candidates)<br/>per-scheme branches"]
        EVAL["Evaluator (offline binary)<br/>compare both rules on one date"]
        KEEL["Keel + Sandcovery sandbox<br/>same binary, staged inputs"]
        HOLD["Impact holds / decisions<br/>changed or unclear cases held"]
        HUMAN["Human approval<br/>amendment, hold clearance, draft"]
        ACT["Activation<br/>approved candidate becomes active"]
        OUT["Outreach<br/>reviewed templates, translation<br/>approve, never send"]
        MCP["MCP tools (scoped)<br/>nine tools, envelope names scheme"]
    end
    REG["Scheme registry + bundles<br/>pmjay (IN) · ireland (IE)<br/>manifest + data files + adapter if needed"]
    FIB["Fictional ferry bundle (tests only)<br/>proof a third scheme needs no engine change"]

    REG -->|"feeds engine per active scheme"| MON
    REG -->|"feeds engine per active scheme"| EXT
    REG -->|"feeds engine per active scheme"| EVAL
    FIB -.->|"same evaluator binary in tests"| EVAL
    PIB -->|"live polling or pinned historical excerpt"| MON
    GOVIE -->|"live polling or pinned historical excerpt"| MON
    MON -->|"historical pinned text (replay)"| EXT
    MON -->|"fresh official text (live trace)"| EXT
    EXT -->|"reviewed candidate only"| HIST
    HIST -->|candidate bytes staged| EVAL
    HIST -->|"same canonical bytes staged"| KEEL
    EVAL -->|"counts + per-case traces"| HOLD
    KEEL -->|"sandbox result must match offline"| HOLD
    HOLD --> HUMAN
    HUMAN --> ACT
    ACT --> OUT
    HOLD -->|"explain_case / get_impact_preview"| MCP
    ACT --> MCP
    OUT -->|"draft_outreach (draft only)"| MCP
```

## Accessible text description of the diagram

For screen readers and plain-text readers, the diagram reads top to bottom
as follows:

1. **Scheme registry and bundles** feed the shared engine for whichever
   scheme is active: the registered India bundle (`pmjay`, AB PM-JAY) and
   Ireland bundle (`ireland`, GP Visit Card for children), each a manifest
   plus data files, plus a small adapter when the source format is new.
   A fictional ferry bundle exists in tests only and proves a third scheme
   runs through the same evaluator binary with no engine change.
2. **Official sources** — India's Press Information Bureau (PIB) and
   Ireland's gov.ie Department of Health pages — are read by per-source
   monitor adapters into the **monitor archive**, which keeps the cited
   bytes and their digests. A source may arrive live or as a pinned
   historical excerpt; the archive labels which.
3. **Agent extraction (SubQ Savant)** drafts a typed candidate rule from
   the archived text and an independent review call must return
   `VERIFIED` before anything is stored. Drafts that are refused stay
   visible to the reviewer as refused; they never become candidates.
4. **Policy history (DoltLite)** stores the candidate on a per-scheme
   branch. Local checks verify every citation against the archive bytes.
5. **Evaluator (offline binary)** compares the earlier and candidate rules
   on every synthetic case at one evaluation date, naming the scheme and
   the digest of every input. **Keel with a Sandcovery sandbox** can run
   the same binary on the same staged inputs; the sandbox result must
   match the offline result and the sandbox is destroyed afterwards.
6. **Impact holds / decisions** place changed or unclear cases on hold
   after activation. Unchanged cases keep their earlier decision.
7. **Human approval** is three separate decisions: approving the exact
   amendment version, clearing a hold with a reason, and approving an
   outreach draft. No assistant tool performs any of them.
8. **Activation** makes the approved candidate the active policy for that
   scheme only.
9. **Outreach** fills a case identifier into a reviewed template locally;
   a translator may see only the generic template. Ripple has no send
   operation and sends nothing.
10. **MCP tools** (nine, scoped to the signed-in reviewer) let an assistant
    inspect evidence and request drafts. Every result is labelled with
    the active scheme, and the assistant cannot approve, clear or send.

## What is data, what is code

Adding a scheme is mostly data. The full guide is
[onboarding-scheme.md](onboarding-scheme.md); [schemes.md](schemes.md)
describes registration and runtime switching.

| Per scheme: data files only | Per scheme: code, only if needed |
|---|---|
| `scheme.json` manifest (id, fields, invariants, `suite_sha256` pin, file paths, outreach language) | A `scheme.Adapter` supplying `Source`, `Recording` and `Instructions` for workspace replay |
| Baseline policy quoting its evidence file; reviewed `tests.json` (pinned by digest) and the fixed evaluation date | A new `monitor.Source` only for a publisher shape the monitor does not yet read (today: PIB-shaped pages and gov.ie Department of Health pages) |
| Synthetic cases, each marked `"synthetic": true` | Optional `GuidanceAdapter`: reviewer guidance on the case detail (Ireland implements it; PM-JAY does not) |
| Evidence documents the baseline quotes verbatim | Drafting-check changes only for amendment shapes beyond "keep the earlier rule, add age limits" |
| One outreach template per language (`en` required, `{{case_id}}` exactly once) | — |

Registered today: `pmjay` (IN, evaluation date 2024-10-29) and `ireland`
(IE, 2023-08-11). A workspace serves one at a time; reviewers switch at
runtime in the header selector (`POST /api/scheme`), the choice persists,
and every `/api/*` request is bound to the active scheme. Switching stops
the old scheme's poller; work already running finishes against its own
state.

## Provenance labels

Every edge is labelled by where its inputs came from. The pitch never
blurs these categories, and no synthetic count is presented as measured
public impact.

| Label | Meaning | Examples |
|---|---|---|
| **Live provider** | A current external call, dated and redacted | Wellknown FetchRouter invocation matched against fresh official bytes (Ireland, #71); SubQ extraction/review and Sandcovery runs in the India workflow (#59) and the fresh gov.ie HTML trace (#71) |
| **Historical input** | Pinned published evidence, replayed offline | The PIB excerpt (SHA-256 `c770a690…f826`) and the Irish archived order/release used by the workspace replay |
| **Simulated (replay)** | Recorded or fixture providers in the demo | Replay-mode extraction replies, the local evaluator in the browser demo, the simulated Malayalam translation of the reviewed template |
| **Fallback** | Labelled degraded path, never silent | Direct official retrieval when a discovery provider returns no match (`direct_official_retrieval`); manual-translation queue when a draft cannot be approved |

Live Ireland honesty note: earlier attempts on the pinned archived text
were refused (local citation failure, then bare `REJECT`/`UNSUPPORTED` at
independent review) and produced no candidate. The dated #71 trace then
obtained a `VERIFIED` candidate from fresh gov.ie HTML. The interactive
workspace replay still uses the pinned historical evidence — the pitch
keeps those three statements separate.

## Trust boundaries

- **No sending.** Ripple exposes no send operation. Outreach ends at an
  approved draft; approval of an amendment, clearance of a hold and
  approval of a draft are distinct human decisions.
- **No case data leaves the workspace.** Providers receive only public
  source text and generic templates with `{{case_id}}` intact. The case
  identifier is filled locally afterwards; tests pin that no case facts
  appear in provider requests.
- **No secrets to providers beyond public text.** Citations are checked
  against archived bytes locally. Model, sandbox and reviewer credentials
  stay in the deployment's secret handling (see
  [credentials.md](credentials.md) and [operations.md](operations.md));
  evidence records hold digests, shortened IDs and verdicts only.
- **Scoped assistance.** MCP tools act only on cases the signed-in
  reviewer may see, resolve the active scheme on each call, label every
  result with it, and refuse cross-scheme run and case IDs.

## Recorded MCP envelope (local replay stills, 13 December 2026)

Captured against a disposable local packaged replay instance built from
this tree (`ripple:t9-10-local`, loopback only, two disposable reviewers
`demo-a`/`demo-b`). Values only; no tokens or passwords are recorded.
The second reviewer (`demo-b`) logged into the workspace successfully
while stills were captured.

- `tools/list` returned nine tools: `check_for_updates`,
  `draft_outreach`, `explain_case`, `get_amendment_diff`,
  `get_impact_preview`, `get_policy_history`, `list_monitored_schemes`,
  `list_pending_amendments`, `list_stale_decisions`.
- `explain_case` for the PM-JAY run `183f2276e17904f13bedf6cff8da983e`
  and case `SYN-003` returned the envelope
  `{"mode":"replay","scheme":"pmjay","result":…}`
  with case group `newly_eligible`, `held: true`,
  hold reason “Previous exclusion requires review under the expansion”,
  old verdict `ineligible`, new verdict `eligible` (matched
  `expansion`), and the expansion citation digest
  `c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826`.
  Birth dates and the clearance audit are kept out of assistant context.
- Same-instance headline results: Ireland run
  `125297de1b574494bb9b8f909f100a8e` — 98 newly eligible, 100 unchanged,
  2 unclear, 0 losing eligibility; PM-JAY run above — 50 / 149 / 1 / 0.
  Both are synthetic-case counts from a local replay, not public impact.

Demonstration stills from this instance live under
[demo/stills/](demo/stills/): the Ireland selector header
(`ie-selector.png`), IE boundary case `SYN-IE-028` (`ie-syn-ie-028.png`),
IE unresolved case `SYN-IE-034` (`ie-syn-ie-034.png`) and PM-JAY boundary
case `SYN-003` (`pmjay-syn-003.png`). Stills show synthetic IDs, names,
dates and counts only; no credential fields are visible.
