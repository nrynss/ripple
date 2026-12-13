# Wellknown discovery fixtures

These synthetic JSON files model the [Wellknown HTTP API](https://wellknown.network/docs/api)
for search, agent status and the current observed MCP tool list. The example
domains, identifiers and surface digest are invented. No tool receives data
from the registry tests.

Run `go test ./internal/discovery` offline. To check only public registry
searches, use the following opt-in probe.

```sh
RIPPLE_LIVE_DISCOVERY=1 go test -count=1 -run '^TestLiveDiscovery$' -v ./internal/discovery
```

On 12 December 2026 the anonymous probe returned five translation candidates
and five retrieval candidates. With an empty local allowlist it chose manual
translation and direct official retrieval. No provider was invoked.

Only operators can configure trusted adapters. Pin the capability, registry
handle, complete public HTTPS endpoint and tool name in `Resolver.Trusted`.
The synthetic tools expect `url` for retrieval or `text` and `target_language`
for translation. The [live translator](../../docs/translation.md) pins its own
schema with `text`, `source_lang` and `target_lang`. Call `Resolver.Use` with a
bounded, credential-free adapter that refuses redirects. Always check
`Result.Fallback` before consuming any returned data. The selected tool
and its evidence remain available for audit if invocation failed.

The [13 December invocation record](../../docs/discovery.md) documents the
separate opt-in live retrieval test and the reviewed Fetch Router pins.
