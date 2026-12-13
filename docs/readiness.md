# Live readiness, 12 December 2026

Recorded for [T8.1](https://github.com/nrynss/ripple/issues/49) with the
[preflight](credentials.md#check-readiness) between 16:55 and 17:15 UTC, plus a read-only look
at the deployment host. No prompt was sent, no sandbox was created and no DNS
record was changed. The DNS row was updated later that day. This table records preflight status. The [13 December deployment](hosting.md) supersedes the DNS, TLS and assistant startup rows. Hosted credentials are separate from the desktop keyring.

| Dependency | Status | Evidence or gap | Owner and resolution |
|---|---|---|---|
| OpenCode Go key and model | Configured | Subscription active. `subq-savant-1.4-free` is listed as free. | None |
| OpenCode Go quota | Configured | The model costs nothing, so it does not draw on the paid allowance. The provider describes it as free for a limited time. | Account owner: move to the paid version when the promotion ends |
| OpenCode Go permitted use | Configured | The account owner confirmed that OpenCode allows use outside a coding agent. | None |
| OpenCode Go data terms | Configured | [No training on requests](https://opencode.ai/docs/console/go/#privacy). The provider retains them and may review them for misuse, so Ripple sends only public text and generic templates. | None |
| Sandcovery key | Configured | Stored, and accepted for a sandbox list at 16:57 UTC. | None |
| Sandcovery key limits | Accepted | The account owner chose to set no limits on the key. No card is on file, and the [runner](../internal/impact/runner.go) caps each run at two minutes and each sandbox at three. | None |
| Sandcovery credit | Configured | The account owner confirmed that the grant is active and that no payment card is on file, so automatic top-up cannot charge. Ripple starts fresh sandboxes and never restores snapshots. | None |
| Wellknown search | Configured | Anonymous search returned HTTP 200. | None |
| Wellknown listing | Verified 13 December | [Ripple Policy Review](mcp.md#wellknown-listing) is discoverable, ownership verified, Bearer access required. | [External client](https://github.com/nrynss/ripple/issues/58) |
| Translation | Verified 13 December | [Faceabot](translation.md) translated a public template without credentials. Case details were filled locally. | Review the Malayalam before approval. |
| Reviewer sign-in | Configured | One reviewer stored. The value meets the service's rules. | None |
| Assistant tokens | **Blocked** | One token stored. The container start script does not load it yet. | [T8.9](https://github.com/nrynss/ripple/issues/54): load it from a secret file. |
| Deployment host | Configured | Linux amd64, Docker 29.1.3, Compose 2.40.3, 2.7 GB memory available and 30 GB disk free. The proxy network exists. | None |
| DNS | Configured | `ripple.nryn.dev` was created on 12 December 2026, proxied through Cloudflare like the host's other sites. It resolves and serves HTTPS, and returns 404 until Ripple is deployed. | None |
| TLS | **Blocked** | Traefik issues valid Let's Encrypt certificates to its other sites. Ripple's [Compose file](../deploy/compose.yaml) names no certificate resolver, so it would get Traefik's default certificate. | [T8.9](https://github.com/nrynss/ripple/issues/54): set the `letsencrypt` resolver |

The Cloudflare token can also edit firewall rules, zone settings and Workers.
A token limited to DNS records in one zone would be safer.
