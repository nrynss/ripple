# Wellknown retrieval evidence

On 13 December 2026 at 04:25 UTC, Ripple found Fetch Router through
[Wellknown](https://wellknown.network/docs/api) and called its anonymous
`fetch_page` MCP tool. All 37 words of Article 2 of
[Ireland’s S.I. 401/2023](https://www.irishstatutebook.ie/eli/2023/si/401/made/en/print)
matched the official source. This is the clause that brought section 4 into
operation on 11 August 2023. The [Irish evidence file](../testdata/policy/ireland/evidence.json)
identifies the separate provision changing the age threshold.

## Reproduce the check

Run from the repository root. The first command is offline. The second
contacts Wellknown, two official sites and the approved anonymous tool. It
uses a temporary database for PIB and does not open an existing workspace.

```sh
go test -count=1 ./internal/discovery ./internal/httpapi ./testdata/policy/ireland
RIPPLE_LIVE_RETRIEVAL=1 go test -count=1 -run '^TestLiveRetrieval$' -v ./internal/discovery
```

The live test requires a verified Irish match. If the source changes, review
the new version before updating the archive. A directory search by itself
cannot pass the check. The PIB check accepts either a verified passage or
labelled direct retrieval. The T9.9 Ireland trace re-runs this match live
and adds a gov.ie release corroboration; see [live Ireland evidence](live-ireland.md).

## What was checked

The [probe](../internal/discovery/live_test.go) fetched the order directly over
HTTPS, compared every byte with the archived HTML and located the entire cited
clause in the official text. The [adapter](../internal/discovery/retrieve.go)
then compared that clause with a second copy obtained through the provider.
It retained Markdown link labels, discarded their destinations and normalized
whitespace. It did not follow embedded links.

| SHA-256 input | Digest |
|---|---|
| Official Irish HTML, fresh and archived | `6aaa8e2954a089914d0ab7a5ec53f517c12489bfdc83a071f4059208fd150fdb` |
| Returned Irish Markdown after the first receipt line | `ef435aa4984e8f1639c7629f412771b3c91062e53cffd588a3d2ecc99a3b9685` |
| Article 2, identical normalized text from both sources | `4bcc843733d69233f7e94437c4e3d334ed6b05bb7bd43b950b27904813e3b272` |
| Direct PIB release 2069177, extracted text | `168394972522cc0b7161bd246d45b8f7e89e9c47fa329cfa49f9155aeb59e63a` |

For [PIB release 2069177](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3)
the direct archive passed verification. The provider returned a tool error
(`too_short` in a separate diagnostic request). Ripple reported
`direct_official_retrieval` with zero matched words. The translation search
returned `manual_translation`. No translator was invoked.

## Selection record

Anonymous [fetch](https://wellknown.network/api/v1/search?q=fetch&protocol=mcp&limit=5)
and [translate](https://wellknown.network/api/v1/search?q=translate&protocol=mcp&limit=5)
searches each returned five results. These are snapshots of directory evidence
on 13 December. The table includes operator inspection of candidates beyond
the resolver's first accepted result. Last success is UTC. A directory label
alone does not establish freshness.

| Candidate | Last success | Decision |
|---|---|---|
| web-fetch | Dec 11 15:31 | Unapproved and older than 24 hours despite a live label |
| fetch-router | Dec 13 00:25 | Selected. Verified anonymous TLS, read-only declaration and exact schema |
| backfill-fetch | Dec 13 03:27 | Unpinned alternative with a different mode contract |
| offweb-gemini-gopher-and-ipfs-fetch-for-agents | Dec 12 20:27 | Unapproved protocols for this HTTPS adapter |
| fetch-extract | Dec 12 21:28 | Requires authentication |
| belindoc-mcp | Dec 13 02:24 | Requires authentication |
| translate | Dec 13 01:26 | Requires source and target fields outside the adapter contract |
| translated-lara-mcp | Dec 12 21:29 | Requires authentication |
| translateai | Dec 13 00:27 | Anonymous TLS evidence incomplete and source language required |
| faceabot-translate | Dec 13 00:25 | Expects target_lang instead of target_language. Requires separate adapter review under [#56](https://github.com/nrynss/ripple/issues/56) |

The [approved record](https://wellknown.network/api/v1/agents/fetch-router/status)
was `ag_stduarpp6zzg`, handle `fetch-router`, endpoint
`https://fetchrouter.dev/mcp`. Registry surface SHA-256 was
`d895021d84cb0cd94a3c532948211318c31f8a16c8e1e40199e6f6ff6d6d041f`.
The [registry declaration](https://wellknown.network/api/v1/agents/fetch-router/tools)
and the endpoint’s own `tools/list` matched the complete pinned input schema
SHA-256 `fafe5a0213d51e50702e471bf3167db32cdb23c66351f8b2aa3634990a277b96`
after Go JSON serialization with sorted keys.

Only the canonical public URL and fixed options `mode=markdown` and
`max_cost=1` enter the tool arguments. Calls use the [anonymous allowance](https://fetchrouter.dev/)
without a key. The client sends no reviewer headers, documents, cases or
provider secrets. It refuses redirects, future or expired observations,
incompatible declarations, unavailable tools and mismatched passages.
Registry lookup has a 35-second deadline and the MCP exchange has 10 seconds.
There is no automatic retry or paid escalation.

## Reviewer experience

In a live workspace, choose **Verify via Wellknown** on a pending PIB release.
The server rechecks the archived bytes before discovery. Only a reviewer can
start this check, once per minute across the running workspace. Scheduled
polls do not call the provider. The inbox reports a 32-word passage match or
the direct source fallback. The result is temporary and specific to that
archive entry. A passage match does not validate every claim or prove that
the release is still current. Only the official archive feeds drafting.
This retrieval probe still uses an empty translator allowlist. The later
[translation check](translation.md) exercises the dedicated Faceabot adapter.
Replay makes no external calls.
