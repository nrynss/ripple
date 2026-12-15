# Hosted replay on Hetzner

Verified on 13 December 2026, 04:10–04:12 UTC for [#54](https://github.com/nrynss/ripple/issues/54).
The [workspace](https://ripple.nryn.dev/) requires reviewer access.
[Health](https://ripple.nryn.dev/health) is public. The service runs the historical
PM-JAY replay with synthetic households. No model, sandbox or translation keys
were deployed.

## Current release

On 15 December 2026, 10:30–10:36 UTC, the hosted replay moved to the build of main at
`9f98764`. Both schemes are served from one container.

| Item | Verified value |
|---|---|
| Build source | `9f98764` |
| Linux amd64 image | `ripple@sha256:446d987d20804d4e25ffdcd640385eb8d82b21fb8899d227b4b15e1841dae4c9` |
| Packaged evaluator SHA-256 | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605`, unchanged |
| Previous image | `ripple@sha256:5ad787fcbd067813a0861e4444f2f2ad37912bcf06a918a024289e5206b0f923` |

Before the switch:
- the container smoke check passed locally;
- the service was stopped and its `/data` volume archived on the host;
- the new image started on a restored copy of that volume, with no network, and served both schemes.

After the switch:
- `/health` returned 200 through Cloudflare;
- anonymous UI and API requests returned 401;
- the reviewer login returned the workspace, listing `ireland` and `pmjay`;
- the workspace switched to Ireland (11 August 2023) and back to PM-JAY (29 October 2024).

To roll back, stop the service, restore that archive to the volume and set
`RIPPLE_IMAGE` back to the previous image. The new build may have migrated the
databases, so never start the previous image on the current volume.

## Release and recovery (13 December 2026)

| Item | Verified value |
|---|---|
| Build source | `1802239ae4990e1f0942ade6776930afa27ad38e` |
| Linux amd64 image | `ripple@sha256:5ad787fcbd067813a0861e4444f2f2ad37912bcf06a918a024289e5206b0f923` |
| Packaged evaluator SHA-256 | `2f2c82f56613b6b07097690521b995e94f715ca07ec815d039ddbe9e83474605` |
| Persistent storage | Single tenant, Compose project `ripple`, volume `ripple_state` at `/data` |

The image was transferred by Docker save/load over SSH. Its digest on the
host and the running container matched the local build. Retain the local image
and a protected export for rollback. This digest is local to Docker, with no
public registry dependency. Previous sandbox evidence does not cover this
packaged evaluator.

For the first deployment the rollback target is the prior unserved route.
From the release directory, run
`docker compose --env-file release.env -p ripple -f compose.yaml stop ripple`.
Preserve storage and the existing DNS record. For subsequent promotion, the
rollback target is the replay digest and volume above. Follow the
[live promotion and rollback procedure](operations.md#promote-a-verified-live-release)
after [provider verification](https://github.com/nrynss/ripple/issues/59).
Restore testing is recorded in the [13 December 2026 drill evidence](drill-evidence.md) for [#60](https://github.com/nrynss/ripple/issues/60).

## External checks

The desktop network reached the public Cloudflare route. For authenticated
checks the HTTPS client ran on the host with a temporary loopback SSH forward
through that desktop to the public hostname on port 443. The client verified
the hostname and TLS chain. Credentials stayed out of the desktop command
line and test output. Direct requests from the server to Cloudflare received
a 403 challenge. [Wellknown verified the endpoint](mcp.md#wellknown-listing) from its network.
Check each external client's network separately. No shared firewall
or proxy settings changed.

| Check | Result |
|---|---|
| HTTP and HTTPS | HTTP 301 to HTTPS. Public health 200 with only `{"status":"ok"}`. Origin verified separately with SNI and a Let's Encrypt certificate for `ripple.nryn.dev`, valid through 13 March 2027. |
| Access | One server-generated reviewer password and an independent assistant token, each 32 random bytes, mounted read-only with mode 0400 for UID 10001. Anonymous UI, workspace API and MCP requests returned 401. Each credential was rejected on the other interface. |
| Signed in | UI and workspace returned 200 in replay mode. MCP listed nine tools with its bearer token. |
| Preview | HTTP 202. The public event stream returned `text/event-stream` and delivered a terminal `done` event. Of 200 households, 50 became eligible, 149 stayed unchanged, one was unclear and none lost eligibility. No amendment was approved. |
| Restart | Restarted only Ripple at 04:11:52 UTC. The same idempotency key returned the same run. Response bytes for run creation, snapshot and diff matched their pre-restart hashes. The event stream again delivered `done`. |
| Shared services | Seven existing containers retained their IDs and uptime. Both public and origin checks stayed at 200 for Kindread, AI-Ville, Keystone, Thutapi, Before Yes and Reprise. The SERP relay returned 403 before and after. Its authenticated operation was outside this check. |

The public-path snapshot SHA-256 before and after restart was
`d0177efdb8b102841aacf89d34d1b1e952a892f9a6d4b004c081cec289a19719`.
