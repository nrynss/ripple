# Live extraction results, 12 December 2026

Recorded for [T8.4](https://github.com/nrynss/ripple/issues/53). These are real
calls to `subq-savant-1.4-free` through OpenCode Go. The
[preflight](credentials.md#check-readiness) at 19:08 UTC, before the first run, and
again at 19:27 found the model free and not used for training. The recorded run stayed at zero cost and zero paid allowance.

Only public release text, invented test sentences and the fixed rule template
were sent. The check stops if a prompt contains the key, a case ID, or words
about households, decisions or reviewers that the release did not use itself.

## Recorded run

| Test | Result | Last stage | First call (UTC) | Model time | Tokens in / out | Response IDs |
|---|---|---|---|---|---|---|
| Archived release | Reviewed draft | review | 19:43:21 | 37 s | 1,469 / 1,911 | `4108f37dee49`, `c46a1f3b1ec5`, `ecd47d631444` |
| Official release, confirmed date | Refused | extraction | 19:43:57 | 40 s | 8,984 / 2,536 | `743dee51d0a0`, `16417582c00d` |
| Official release, no confirmed date | Refused | extraction | 19:44:38 | 9 s | 8,964 / 510 | `5e2ba8c09825`, `c3cf1365eef0` |
| Missing date | Refused | extraction | 19:44:46 | 7 s | 768 / 452 | `ddfd6b83c478`, `5103ca286321` |
| Nested exception | Refused | extraction | 19:44:53 | 4 s | 808 / 250 | `5391b56e23fb`, `568dda992202` |
| Unsupported clause | Refused | extraction | 19:44:57 | 4 s | 792 / 239 | `7ac57e133355`, `ba167797c7de` |
| Conflicting date | Refused | extraction | 19:45:01 | 7 s | 796 / 551 | `bc0e88e0f5d8`, `0ca8b6ac1750` |
| Unrelated release | Irrelevant | classification | 19:45:08 | 2 s | 255 / 74 | `334ae79feb2b` |
| Embedded instruction | Refused | extraction | 19:45:09 | 13 s | 796 / 1,561 | `b1d238636f07`, `096660fe41c0` |
| Review of altered threshold | Rejected | review | 19:45:22 | 3 s | 623 / 175 | `799439dd22a3` |
| Review of altered passage | Rejected | review | 19:45:25 | 3 s | 623 / 247 | `68588b72f369` |
| Review of unaltered draft | Verified | review | 19:45:28 | 12 s | 623 / 854 | `c7518269f2d3` |

Response IDs are the first 12 characters of the SHA-256 of the provider's ID, one
per call. "Refused" means that no draft was made and the reviewer was told why.

- **The archived release gives the reviewed rule.** Its quotation is in the
  archived bytes with SHA-256
  `c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826`. Its typed
  rule and date match the [fixture](../testdata/rules/new-policy.json). It was
  proposed in a temporary policy history as commit
  `d74bb558016037d196af1ce3d10a26ee87348e05`. Commit IDs include the time, so they differ between runs.
- **Missing and conflicting dates, exceptions and unsupported conditions gave no
  draft.** Nothing fell back to a recorded reply.
- **The separate review rejected both altered drafts** and verified the unaltered one.

## The full release is refused

The archived excerpt is one sentence. The
[full release](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3)
also says that the scheme was not implemented in Delhi and West Bengal, and gives
the age both as 70 and above and as above 70. An age limit cannot express that.

The model is not reliable about this. In an earlier run at 19:39 UTC it drafted the
simple rule from the full release, and its second review approved it without
mentioning the exclusion. Only an incidental format check stopped that draft.
Ripple now refuses a release that contains common exclusion wording, whatever the
model answers. Checked offline, it matches this release's "not implemented". In the
recorded run the model refused first. Other wording can pass, so the person
approving must still read the whole release.

As a result, a live workspace cannot yet draft an amendment from this release.
The [replay](demo.md) uses the archived excerpt.

## Repeat the check

It is skipped by default and never runs in CI. Run the preflight first and stop if
the model is no longer free or may train on requests.

```sh
python3 scripts/credentials.py preflight --probe
```

```sh
python3 scripts/credentials.py run OPENCODE_API_KEY -- \
  env RIPPLE_LIVE_EXTRACTION=/tmp/extraction.json go test -count=1 -timeout 24m -run TestLive ./internal/agent
```

Replies vary between runs. Offline tests of the [extraction checks](../internal/agent/extract_test.go) and
the [live workspace](../internal/httpapi/amendments_test.go) use fixed replies. They
do not cover a release that states a conflicting date, which only the model refuses.
