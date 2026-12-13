# Credentials

Ripple's credentials live in the desktop keyring. [credentials.py](../scripts/credentials.py)
finds them by variable name and never prints a value. Anyone working on Ripple,
including a coding agent, should use it instead of calling `secret-tool`.

| Variable | Keyring attributes | Used for |
|---|---|---|
| `OPENCODE_API_KEY` | `service opencode-go` | Policy extraction and review with SubQ Savant |
| `SANDCOVERY_API_KEY` | `service sandcovery account ripple` | Sandbox runs |
| `RIPPLE_REVIEWERS` | `service ripple kind reviewers` | Workspace sign-in |
| `RIPPLE_MCP_TOKENS` | `service ripple kind mcp-tokens` | Assistant access |
| `CLOUDFLARE_DNS_API_TOKEN` | `service cloudflare kind dns` | The workspace's DNS record |
| `RIPPLE_DEPLOY_SSH` | `service ripple kind deploy-ssh` | Deployment login as `user@host`. The SSH key stays in `~/.ssh`. |
| `WELLKNOWN_API_KEY` | `service wellknown kind api-key` | Registering and managing Ripple's listing |
| `WELLKNOWN_CLAIM_URL` | `service wellknown kind claim-url` | Ownership claim, issued at registration |

Wellknown search and [Faceabot translation](translation.md) are anonymous.
Neither requires the Wellknown listing key.

## Run a command with a credential

Name each credential the command needs. The command receives those and none of
the others listed above.

```sh
python3 scripts/credentials.py run SANDCOVERY_API_KEY -- go test ./internal/impact
```

Never print a value, pass one as an argument or write one to a file in the
repository. A worktree needs no setup because the keyring belongs to the desktop
session. If the keyring is locked, the command reports that and stops. CI has no
keyring and needs no credentials.

## Owner confirmations

Some account settings cannot be read with an API key. `run` withholds
`OPENCODE_API_KEY` and `SANDCOVERY_API_KEY` until the account owner has checked
the related settings. Record the date of each check in
[confirmations.json](../deploy/confirmations.json). An agent must not fill in a
date without the owner's answer.

`--probe` checks that the model is still listed as free and does not train on
requests. When the free promotion ends and a paid version is available, change
the model in [client.go](../internal/agent/client.go) and `credentials.py`.
Recheck its price, its training terms and the **Use balance** setting first.

| Confirmation | Where to check |
|---|---|
| `opencode-permitted-use` | Confirm that [Go](https://opencode.ai/docs/console/go/) accepts use outside a coding agent |
| `sandcovery-sponsored-hours` | Dashboard, Billing: sponsored vCPU-hours left, expiry date and automatic top-up |

## Add or rotate a credential

`set` prompts without echoing. It refuses to replace a stored value unless you
add `--replace`.

```sh
python3 scripts/credentials.py set SANDCOVERY_API_KEY
python3 scripts/credentials.py generate reviewer
```

`generate` creates a random password and assistant token for each reviewer ID.

## Check readiness

```sh
python3 scripts/credentials.py preflight
python3 scripts/credentials.py preflight --probe --host ripple.example.org
```

The first form makes no network call. `--probe` adds free, read-only calls: plan
usage, model and sandbox lists, DNS zones, the public certificate and an
anonymous Wellknown search. It creates nothing and sends no prompt. The exit
code is 0 only when every check is ready. See the [latest report](readiness.md).
