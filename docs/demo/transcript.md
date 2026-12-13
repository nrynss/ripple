# Ripple walkthrough

Silent captioned video, 2 minutes 20 seconds (recorded 13 December 2026 against a local packaged replay build). The recorder simulates the reviewer for amendment approval, hold clearance and draft approval. Timestamps below match the on-screen caption bar. **[Packaged build replay · synthetic data]** marks segments filmed in the local replay workspace; **[recorded live evidence]** marks static cards summarising earlier live traces — those provider calls did not happen during this recording; **[live MCP call]** marks the one segment where the recording script called this replay instance's MCP endpoint live and rendered the result. The deployed health segment is labelled where it appears.

## 00:00  One shared engine, many welfare schemes

Ripple — one shared engine, many welfare schemes. Packaged build replay · Synthetic data · Historical evidence where labelled. **[Packaged build replay · synthetic data]**

## 00:09  Switch schemes: India to Ireland

One engine, many schemes — starting with AB PM-JAY (India), then switching this replay to Ireland. The header shows the jurisdiction, scheme name and evaluation date for each: IN · AB PM-JAY · 29 October 2024, then IE · Ireland GP Visit Card (children) · 11 August 2023. **[Packaged build replay]**

## 00:18  Ireland: the historical gov.ie release

Ireland — historical gov.ie release in a pinned replay · Department of Health announcement. The inbox and rule review show the archived Department of Health release and the complete cited expressions side by side. This workspace is a historical replay: no live provider is called here. **[Packaged build replay · historical inputs]**

## 00:29  Ireland: preview before approval

Ireland — run the preview: the cited rule is checked against all 200 synthetic cases before approval. Validation passes and the results match the independent offline run in this replay. **[Packaged build replay]**

## 00:33  Ireland: impact counts

Ireland — impact: 98 newly eligible · 100 unchanged · 2 unclear · 0 losing eligibility, across 200 synthetic households. **[Packaged build replay · synthetic data]**

## 00:36  Ireland: SYN-IE-028, the 8th-birthday boundary

SYN-IE-028 turns 8 on 11 August 2023: an exact 8th birthday is outside "under 8", so this synthetic case stays unchanged. The detail shows both rule traces and their citations. **[Packaged build replay · synthetic data]**

## 00:43  Ireland: SYN-IE-034 stays unresolved

SYN-IE-034 has no date of birth, so the result is unclear. The guidance panel says registration guidance is unclear and a caseworker should confirm the facts; Ripple does not guess. **[Packaged build replay · synthetic data]**

## 00:51  Ireland: human approval

Ireland — a human approves the exact previewed version in this replay (sign-off; nothing is sent). The approved amendment becomes active in this replay only. **[Packaged build replay]**

## 00:55  Switch back to India

India — switch the same replay back to AB PM-JAY · Evaluation date 29 October 2024. **[Packaged build replay]**

## 00:58  India: preview the senior expansion

India — PM-JAY senior expansion: run the preview before anyone approves. The cited PIB passage adds people aged 70 and over while preserving earlier coverage. **[Packaged build replay]**

## 01:02  India: approve, then inspect the holds

India — approve the reviewed amendment, then inspect the holds it creates. Impact shows 50 newly eligible, 149 unchanged, 1 unclear and 0 losing eligibility, with 51 cases on hold for human review. **[Packaged build replay · synthetic data]**

## 01:09  India: SYN-003 turns 70

SYN-003 turns 70 on the evaluation date: the earlier rule excluded this household and the cited expansion includes it. The reviewer records a reason — "Verified the birthday against the cited age test" — and clears the hold; 51 holds become 50. **[Packaged build replay · synthetic data]**

## 01:19  India: Malayalam draft, approved and never sent

India — Malayalam draft (replay translator: simulated provider, case ID filled locally) · Approved, never sent. The screen labels the source "Replay tool · demo/translate" and shows the English template with SYN-003 inserted locally. This is a fallback simulation: no translation provider was called in this replay. A separate live Faceabot translation is recorded in [translation.md](../translation.md). The draft is approved for the record; Ripple sends nothing. **[Packaged build replay · synthetic data · fallback: simulated translator]**

## 01:31  Evidence: Wellknown source check

Evidence — Wellknown source check: SI 401/2023 and the gov.ie release matched official text (live trace, 13 Dec 2026). FetchRouter, found through Wellknown, returned both passages: all 37 words of Article 2 of SI 401/2023 matched (clause SHA-256 `4bcc843733d6…b272`), and a 32-word passage of the gov.ie release matched with no fallback (SHA-256 `6478e5a6afb2…36ba`). Full digests: [live-ireland.md](../live-ireland.md) and [discovery.md](../discovery.md). **[Recorded live evidence, 13 December 2026 — not this replay session]**

## 01:40  Evidence: extraction and sandbox receipts

Evidence — live extraction and sandbox traces: zero-cost model calls, sandboxes destroyed, results matched. PM-JAY (12 December 2026): `subq-savant-1.4-free` via OpenCode Go at zero cost, independent review VERIFIED (response hash `c7518269f2d3`); Sandcovery sandbox `sbx_…7e82b6` destroyed, results SHA-256 `51ba7445c6bf…a27`, all 200 matched offline. Ireland (13 December 2026): a separate live run extracted the gov.ie rule, passed independent review (VERIFIED, hash `a1b2e433e2d1`), and its sandbox `sbx_…7b9883` was destroyed with results SHA-256 `3d4fadf16125…5f3` (98 / 100 / 2). Honest scope note: what precedes this card is the pinned historical replay workspace; the live traces are separate recorded evidence — see [extraction.md](../extraction.md), [sandbox-evidence.md](../sandbox-evidence.md) and [live-ireland.md](../live-ireland.md). **[Recorded live evidence, 12–13 December 2026 — not this replay session]**

## 01:51  Independent assistant evidence: MCP

Independent assistant evidence — MCP tools/list and explain_case SYN-003, called live (envelope scheme=pmjay). The recording script called this replay instance's MCP endpoint server-side (browser-origin MCP calls are refused by design), listed the nine tools, read the impact preview (50 / 149 / 1 / 0), and explained SYN-003: ineligible under the earlier rule, eligible under the expansion. The Bearer token was sent in a header only and is never rendered. The assistant can read and explain; it cannot approve, clear holds or send. **[Live MCP call against the local replay]**

## 02:05  Synthetic data only

Synthetic data only · No measured public impact claim · Submission package and transcript linked in the repository ([submission.md](../submission.md), [demo.md](../demo.md)). **[Packaged build replay]**

## 02:13  Deployed health endpoint

Deployed replay health endpoint — ripple.nryn.dev/health (separate from the local packaged replay above). This final segment was captured from the deployed replay's public health endpoint, which returns `{"status":"ok"}` without a login. It is the only deployed-host footage in the video; everything before the close card is the local packaged build. **[Deployed endpoint]**
