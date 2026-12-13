# Malayalam draft verification

On 13 December 2026 at 04:47:10 and 04:48:53 UTC, Ripple discovered Faceabot through
[Wellknown](https://wellknown.network/api/v1/search?q=translate&protocol=mcp&limit=5)
and called `faceabot-translate/translate_text` once per opt-in run.
The tool returned Malayalam with the single placeholder intact. Ripple filled
it locally after a test reviewer cleared the hold on synthetic case SYN-003.
No message was sent.

## Public sample

The [English template](../schemes/pmjay/outreach.en.txt) is shared by all
cases. The only tool arguments were this text, `source_lang=en` and
`target_lang=ml`. No login, token, case identifier, household fields or
policy documents were supplied to the tool.

> Case {{case_id}}. AB PM-JAY now covers people who have reached their 70th birthday, including those who are exactly 70 years old. Please contact your caseworker to check whether this change applies to you.

The tool returned this generic machine translation.

> കേസ് {{case_id}}. AB PM-JAY ഇപ്പോൾ 70 വയസ്സ് പൂർത്തിയാക്കിയവരെ ഉൾപ്പെടുത്തുന്നു, 70 വയസ്സ് തന്നെ ഉള്ളവരെ ഉൾപ്പെടെ. ഈ മാറ്റം നിങ്ങൾക്ക് പ്രയോഗിക്കപ്പെടുന്നുവോ എന്ന് പരിശോധിക്കാൻ നിങ്ങളുടെ കേസ് വർക്കറുമായി സമ്പർക്കം പുലർത്തുക.

The locally filled draft begins **കേസ് SYN-003.** The test checked that every
other character was unchanged. SHA-256 of the UTF-8 strings without a trailing
newline was `3c8ee95e07867a0578c88044c06402cd3fd628aea0c6de2c9945cfe0cb1723f2` for
English and `e7f6666e08bcef38c6db9c1af3cb2ca07911f02eca8498b03a07bdbce1dc34a1` for
Malayalam. Both runs returned the same text. Future translations can differ.

The first exploratory translation of “70 and over” could be read as excluding
someone aged exactly 70. The revised English explicitly includes that boundary.
A reviewer still needs to check the scheme name, age threshold and invitation
to confirm eligibility. A script and placeholder check cannot establish the
meaning of a translation. The automated test approval exercises storage only.

## Why this provider

The earlier [discovery check](discovery.md) left Faceabot unapproved because
its field names differed from the generic adapter. This [dedicated adapter](../internal/discovery/translate.go)
supports its exact declaration. The [registry observation](https://wellknown.network/api/v1/agents/faceabot-translate/status)
showed an anonymous endpoint with matching TLS hostname and valid chain,
last successful at 00:25:33 UTC on 13 December. The server described the
service as free and keyless. Ripple checked the [listed tool](https://wellknown.network/api/v1/agents/faceabot-translate/tools)
and the server's live MCP declaration before invocation.

| Pin | Observed value |
|---|---|
| Handle and registry ID | `faceabot-translate` · `ag_h4dx35tvccph` |
| HTTPS endpoint | `https://faceabot.com/tools-mcp/translate` |
| Tool and protocol | `translate_text`, read-only, MCP `2025-06-18` |
| Registry surface SHA-256 | `87338624e8440b870c00df1181ca1cb592682926ec0ddd6b21585ad090853edc` |
| Complete input schema SHA-256 | `1d5b4d65e935af2094e42b29b060015e8f13ecfd80a102cfdb2b86aac71fae41` |

The resolver refuses observations outside the preceding 24 hours. Discovery
failure, a changed declaration, a tool error, a wrong language or an invalid
placeholder leaves the case queued for manual translation with no approval
action. Opening a saved queue entry does not automatically retry the provider.

## Reproduce and review

Run the offline checks from the repository root. The browser tests use local
responses and cover keyboard navigation, source attribution and the manual queue.

```sh
go test -race -count=1 ./internal/discovery ./internal/outreach ./internal/httpapi
(cd web && npm test)
```

The [opt-in check](../internal/httpapi/live_translation_test.go) uses a temporary
workspace with synthetic cases and local substitutes for PIB, model extraction
and sandbox execution. Only directory discovery and translation use live
services. The test pins the public input digest and fails on a manual fallback.
The combined provider workflow is tracked in [#59](https://github.com/nrynss/ripple/issues/59).

```sh
RIPPLE_LIVE_TRANSLATION=1 go test -count=1 -run '^TestLiveTranslation$' -v ./internal/httpapi
```

The held case returned HTTP 409. After clearance the probe prepared the draft,
rejected a stale digest with 409, recorded the synthetic reviewer's approval
and reopened the workspace. The full response, including draft digest,
reviewer and timestamp, was byte-identical after restart. Separate offline
tests reject missing or repeated slots, changed decisions and restored holds.
