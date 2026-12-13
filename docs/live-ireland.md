# Irish GP Visit Card live verification

On **13 December 2026 at 15:15 UTC**, the [#71 trace](../tests/e2e/live_ireland_test.go)
ran from source discovery through independent review, sandbox evaluation,
simulated approval and cleanup in 440.75 seconds. The fresh Department of
Health HTML supplied the amendment. All 200 synthetic results matched the
offline evaluator and the independent Irish answer key.

In Ripple, select **Ireland → Inbox → Past provider verification** for the
dated receipt. It describes this run, separate from the current workspace.
The public deployment was unchanged.

## What changed after the refusals

The [earlier attempts](https://github.com/nrynss/ripple/blob/64b869d4d8d986e9e10bc3a56d7b4323a078b228/docs/live-ireland.md)
produced bare `REJECT` and `UNSUPPORTED` responses. The original review
request omitted the prior expression. It is impossible to infer the model’s
specific objection from those tokens.

The Irish adapter now explains the [population and coverage assumptions](sources-ireland.md)
and separates eligibility from registration, automatic extensions and the
separate income expansion. The independent call receives the prior expression.
Neither prompt supplies the target age or the answer key. Only `VERIFIED`
passes. Recognized refusal categories map to fixed local messages. Local
citation, date, condition and exclusion checks remain in force.

## Wellknown and FetchRouter

The trace searches Wellknown anonymously for the `fetch` capability over
MCP, inspects the live declarations, and only then calls the pinned tool.
Discovery alone does not qualify: each result below is an actual invocation
checked against a fresh direct fetch of the official source.

| Item | Value |
|---|---|
| Query | capability `fetch`, protocol `mcp`, limit 5 (anonymous) |
| Attempts | `web-fetch` refused as an unapproved destination; `fetch-router` selected: "live approved endpoint and compatible schema" |
| Selected provider | record `ag_stduarpp6zzg`, handle `fetch-router`, endpoint host `fetchrouter.dev` |
| Tool call | `fetch_page` with only the canonical official URL, `mode=markdown`, `max_cost=1` |
| Registry/tool requests | 17 recorded requests in the manifest, all HTTP 200/202, hosts `wellknown.network` and `fetchrouter.dev` only |

### SI 401/2023 (required match)

A plain direct fetch of the order print view returned bytes identical to
the archived HTML, and the cited Article 2 clause (37 words) was located in
the official text before any provider was consulted.

| SHA-256 input | Digest |
|---|---|
| Official Irish HTML, fresh and archived | `6aaa8e2954a089914d0ab7a5ec53f517c12489bfdc83a071f4059208fd150fdb` |
| Article 2 clause, identical normalized text from both sources | `4bcc843733d69233f7e94437c4e3d334ed6b05bb7bd43b950b27904813e3b272` |
| Returned Irish Markdown after the first receipt line | `ef435aa4984e8f1639c7629f412771b3c91062e53cffd588a3d2ecc99a3b9685` |

These are byte-for-byte the digests recorded in
[discovery](discovery.md) on 13 December 2026. `VerifyRelease` returned no
fallback, a selected provider, and 37 matched words.

### gov.ie press release (freshness and corroboration)

The pinned release was fetched directly over HTTP/1.1 with the Irish
source's browser user agent — the transport the monitor itself builds for
gov.ie — and answered HTTP 200. The text extracted from that fresh page was
trimmed to the opening announcement, and `VerifyRelease` was called with
the canonical release URL and that text.

| SHA-256 input | Digest |
|---|---|
| Fresh gov.ie page body | `642fe4e6bed4145e7ae4d3c2509269f1ff04f54a877f90ed9439d7a46951c04d` |
| Text extracted from the fresh page | `2318a576088e5482964ff6c69ba00358bd2c1d6f02fcd1a90284fc6c317b0de4` |
| Matched 32-word passage | `6478e5a6afb2bef717206ba2f400bb1a156de2eed53e1d0f65fc861c51ee36ba` |
| Returned release Markdown after the first receipt line | `2745317d851547aca5f218c6f3f6d7fe4a5c3fa848ddabde0904129916e450d4` |

Verdict: **matched**, 32 words, no fallback, `MatchedWords` and the
retrieved-page digest populated. This exercises the
gov.ie branch of the `VerifyRelease` allowlist added for T9.9
(`^https://www.gov.ie/en/department-of-health/press-releases/[a-z0-9]+(?:-[a-z0-9]+)*/$`,
with the default 32-word windows for non-Irish-order URLs). Offline tests
cover the canonical shape end to end through a fake transport and refuse
near misses (plain http, another host, a missing trailing slash, an
uppercase slug, a query string, the bare index path, another department,
and an empty hyphen segment) before any transport call.

## Live extraction and independent review

At 15:13 UTC the keyring preflight confirmed that `subq-savant-1.4-free`
was listed, free and without training, Sandcovery accepted the key and
Wellknown search returned HTTP 200. The two [owner confirmations](../deploy/confirmations.json)
were dated 12 December. The deployment hostname was unset and unused.

1. The archived text (SHA-256 `5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2`)
   failed local citation validation even after repair. It produced no
   reviewed candidate and supplied no evaluation input.
2. The monitor read the freshly downloaded HTML through a historical transport
   restricted to the listing and release. Its text digest matched the direct
   extraction above. The **first** HTML extraction used one local repair,
   followed by one independent review returning `VERIFIED`. No further
   attempts ran. The harness permits up to three HTML attempts. Production
   never retries an independent refusal within a call.
3. The cited sentence begins “From today, Friday 11 August 2023” and ends
   “all children aged under 8 in Ireland.” Its SHA-256 is
   `53361928de7543ab56da41d6c56fd83ef2588041ea2fb18a861a1d98064086d7`.
   The candidate preserves the original coverage and adds age below eight
   from 11 August 2023. The trace checked the expression, date and HTML
   digest before committing the generated bytes to temporary policy history.

All seven calls returned HTTP 200 and reported zero cost. IDs below are
12-character prefixes of SHA-256 hashes of response IDs.

| UTC | Source | Call | Response hash | Total tokens |
|---|---|---|---|---:|
| 15:15:24 | Pinned | classification | `d005c04f3c80` | 2341 |
| 15:15:29 | Pinned | extraction | `ba90d85af422` | 7235 |
| 15:16:55 | Pinned | extraction | `ab33adef0fb3` | 11088 |
| 15:20:09 | HTML | classification | `b4550079ea53` | 543 |
| 15:20:11 | HTML | extraction | `172dce5645b2` | 2978 |
| 15:20:26 | HTML | extraction | `8e154cecc81c` | 4703 |
| 15:21:05 | HTML | review | `a1b2e433e2d1` | 4047 |

## Sandcovery through Keel

Run `live-ireland-20261213T152136` used one new sandbox `sbx_…7b9883`
on EC2 with 2 vCPUs, 4096 MiB and a 180-second TTL. The provider recorded
creation at 15:21:37.019 UTC, start at 15:21:41.004 and destruction at
15:22:11.495. Its estimate was **1,488 micro-USD** ($0.001488), before any
sponsored allowance. Both status and end reason were `destroyed`. Ripple
recorded `verified` and `destroyed`, with zero running sandboxes before
and after the run.

| Staged input | SHA-256 |
|---|---|
| `cases.json` | `ed006e225683e384587c79ec0f902b0fa9dc8539753c923975a14c53033df623` |
| `new-policy.json` | `6b316cae73b5e0e4d1f84a13d10fb1166e7cb7ece8d4f646ecf0a1a237e35d90` |
| `old-policy.json` | `3d21fc98494e68f8bd8a4abf964f6e312b67f7ef8226b4ef0315478db93c6179` |
| `ripple-eval` | `8d52f6f2c40ecd5d589034a755d3b43c63193a25cbc43064f28692e778a88821` |
| `scheme.json` | `a79a895b468037242f26e99b1cf36eaea6f8d30d6a41bb3f8f2b3f2f139fd876` |
| `tests.json` | `f4818ccfaa86de154cbd3fa67b08f0004607a3b0f8a3d4aecce45d1d0dfa3438` |

The committed candidate matched `new-policy.json` byte for byte. The sandbox
and offline report shared SHA-256
`3d4fadf1612531b2673ad00ced101aa149bb4763a98d550f0e358e75985b35f3`.
The comparison matched in full. The independent check joined all 200 cases
by ID and found **98 newly eligible, 100 unchanged, 2 unclear and 0 losses**.

## Approval and follow-up

- A stale approval failed without moving the active pointer. A simulated
  authenticated reviewer activated policy commit `10028be05ec980f49c213f4ae8c00a3b8f374a72`.
- Impact review placed 100 holds. The trace verified separate extension and
  registration examples, cleared one synthetic hold and approved the English
  template locally. No translation call or message delivery occurred.
- A separate authenticated live workspace reported Ireland, IE, 11 August
  2023 and both schemes. Its manual monitor check returned HTTP 200 with
  three listed, three found and zero failures.

The live run used the production change in `fcbfc0f`. Subsequent test-only
changes restricted reply recording, guarded short IDs and aligned the HTML
approval check with the workspace monitor. The successful run had already
verified the quotation against raw HTML bytes. The dated inbox receipt was
added after the run.

## Repeat it

Run [preflight](credentials.md#check-readiness) first. Stop if model pricing,
training terms, owner confirmations or sandbox access no longer qualify.
The opt-in test uses public sources and synthetic cases. A successful run
creates a billable sandbox. The normal offline suite skips it.

```sh
python3 scripts/credentials.py preflight --probe
```

```sh
out=$(mktemp -d)
RIPPLE_LIVE_IRELAND=1 RIPPLE_LIVE_IRELAND_OUT="$out/receipt.json" \
  python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
  go test -run '^TestLiveIreland$' ./tests/e2e -v -count=1 -timeout 30m
```

Keep the private manifest local. It records public citations, response
digests, verdict tokens, usage and shortened sandbox identifiers.
