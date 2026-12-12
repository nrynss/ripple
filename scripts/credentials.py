#!/usr/bin/env python3
"""Keep Ripple's credentials in the desktop keyring and report readiness.

No command prints a credential. See docs/credentials.md.
"""
import argparse
import datetime
import getpass
import json
import os
import pathlib
import re
import secrets
import socket
import ssl
import subprocess
import sys
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
CONFIRMATIONS = ROOT / "deploy" / "confirmations.json"
AGENT = "Ripple-Preflight/1.0"
MODEL = "subq-savant-1.4-free"

# Variable: secret-tool attributes. Attributes are not secret.
KEYRING = {
    "OPENCODE_API_KEY": ("service", "opencode-go"),
    "SANDCOVERY_API_KEY": ("service", "sandcovery", "account", "ripple"),
    "RIPPLE_REVIEWERS": ("service", "ripple", "kind", "reviewers"),
    "RIPPLE_MCP_TOKENS": ("service", "ripple", "kind", "mcp-tokens"),
    "CLOUDFLARE_DNS_API_TOKEN": ("service", "cloudflare", "kind", "dns"),
    "RIPPLE_DEPLOY_SSH": ("service", "ripple", "kind", "deploy-ssh"),
    "WELLKNOWN_API_KEY": ("service", "wellknown", "kind", "api-key"),
    "WELLKNOWN_CLAIM_URL": ("service", "wellknown", "kind", "claim-url"),
}
# Issued by Wellknown during T8.10, so its absence is expected until then.
LATER = {"WELLKNOWN_CLAIM_URL"}

# What the account owner must confirm before a key is released to a command.
CONFIRM = {
    "opencode-permitted-use": "OpenCode Go accepts use outside a coding agent",
    "sandcovery-sponsored-hours": "The sponsored vCPU-hour grant is active, with hours left, and automatic top-up is off",
}
GATES = {
    "OPENCODE_API_KEY": [c for c in CONFIRM if c.startswith("opencode-")],
    "SANDCOVERY_API_KEY": [c for c in CONFIRM if c.startswith("sandcovery-")],
}
TOKEN = re.compile(r"[A-Za-z0-9._-]{1,128}")


class Unavailable(Exception):
    """The keyring cannot answer. This differs from a missing item."""


def secret_tool(*args, value=None):
    try:
        return subprocess.run(["secret-tool", *args], input=value, text=True, capture_output=True, timeout=30)
    except FileNotFoundError:
        raise Unavailable("secret-tool is not installed") from None
    except subprocess.TimeoutExpired:
        raise Unavailable("the keyring did not answer, so it may be locked") from None


def lookup(name):
    """Return the value or an empty string. The environment wins, for CI."""
    if os.environ.get(name):
        return os.environ[name]
    result = secret_tool("lookup", *KEYRING[name])
    if result.returncode and result.stderr.strip():
        raise Unavailable("the keyring returned an error")
    return result.stdout.rstrip("\r\n") if result.returncode == 0 else ""


def store(name, value):
    result = secret_tool("store", "--label", f"Ripple {name}", *KEYRING[name], value=value)
    if result.returncode or secret_tool("lookup", *KEYRING[name]).stdout.rstrip("\r\n") != value:
        raise Unavailable(f"could not store {name}")


def string_map(value):
    try:
        data = json.loads(value)
    except ValueError:
        return None
    if not isinstance(data, dict) or not data or not all(isinstance(v, str) for v in data.values()):
        return None
    return data


def problem(name, value, reviewers=""):
    """Describe an unusable value without quoting it."""
    if name == "SANDCOVERY_API_KEY" and not value.startswith("ak_"):
        return "expected a key starting with ak_"
    if name == "WELLKNOWN_API_KEY" and not value.startswith("wk_"):
        return "expected a key starting with wk_"
    if name == "RIPPLE_DEPLOY_SSH" and not re.fullmatch(r"[a-z_][a-z0-9_-]*@[A-Za-z0-9.:-]+", value):
        return "expected user@host"
    if name == "WELLKNOWN_CLAIM_URL" and not value.startswith("https://"):
        return "expected an HTTPS URL"
    if name not in ("RIPPLE_REVIEWERS", "RIPPLE_MCP_TOKENS"):
        return "contains whitespace" if re.search(r"\s", value) else ""
    data = string_map(value)
    if data is None:
        return "expected a JSON object of strings"
    if name == "RIPPLE_REVIEWERS":
        if any(not TOKEN.fullmatch(k) or len(v.encode()) < 16 for k, v in data.items()):
            return "each reviewer needs a simple ID and a password of at least 16 bytes"
        return ""
    users = string_map(reviewers) or {}
    if any(not TOKEN.fullmatch(v) or len(v) < 32 for v in data.values()) or len(set(data.values())) != len(data):
        return "each token must be unique, with 32 to 128 simple characters"
    if not set(data) <= set(users) or set(data.values()) & set(users.values()):
        return "tokens must belong to existing reviewers and differ from their passwords"
    return ""


def confirmations():
    data = json.loads(CONFIRMATIONS.read_text())
    if set(data) != set(CONFIRM):
        raise SystemExit(f"{CONFIRMATIONS.name} must list exactly: {', '.join(CONFIRM)}")
    for name, when in data.items():
        if when is not None:
            try:
                datetime.date.fromisoformat(when)
            except (TypeError, ValueError):
                raise SystemExit(f"{name} must be null or a YYYY-MM-DD date") from None
    return data


def get(url, key=""):
    headers = {"User-Agent": AGENT}
    if key:
        headers["Authorization"] = "Bearer " + key

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args):
            return None

    try:
        with urllib.request.build_opener(NoRedirect).open(urllib.request.Request(url, headers=headers), timeout=20) as r:
            return r.status, json.loads(r.read(4 << 20))
    except urllib.error.HTTPError as e:
        return e.code, None
    except (OSError, ValueError):
        return 0, None


def probe_opencode(key):
    """Both reads are free. Neither sends a prompt."""
    code, usage = get("https://opencode.ai/inference/go/v1/usage", key)
    if code != 200:
        return "blocked", f"usage read returned HTTP {code}"
    used = ", ".join(f"{n} {m.get('percent')}%" for n, m in usage.get("usage", {}).items())
    code, models = get("https://opencode.ai/inference/go/v1/models", key)
    model = next((m for m in (models or {}).get("data", []) if m.get("id") == MODEL), None)
    if code != 200 or model is None:
        return "blocked", f"{MODEL} is not listed"
    price = model.get("cost", {}).get("text", {})
    if price.get("input", {}).get("price") != 0 or price.get("output", {}).get("price") != 0:
        return "blocked", f"{MODEL} is no longer free"
    if model.get("go", {}).get("training") is not False:
        return "blocked", f"{MODEL} may train on requests"
    return "configured", f"subscription active, {MODEL} listed, free and without training. Paid allowance used: {used}"


def probe_sandcovery(key):
    """List this key's own sandboxes. Nothing is created."""
    code, _ = get("https://www.sandcovery.com/api/v1/sandboxes", key)
    if code != 200:
        return "blocked", f"sandbox list returned HTTP {code}"
    return "configured", "key accepted for a sandbox list"


def probe_cloudflare(key):
    code, zones = get("https://api.cloudflare.com/client/v4/zones", key)
    if code != 200 or not zones.get("result"):
        return "blocked", f"zone list returned HTTP {code}"
    return "configured", "zone readable"


def probe_host(host):
    """Return separate DNS and TLS rows for the public hostname."""
    try:
        socket.getaddrinfo(host, 443, type=socket.SOCK_STREAM)
    except OSError:
        return ("missing", "no address record"), ("missing", "waiting for DNS")
    try:
        with socket.create_connection((host, 443), timeout=15) as raw:
            with ssl.create_default_context().wrap_socket(raw, server_hostname=host) as tls:
                return ("configured", "resolves"), ("configured", "valid until " + tls.getpeercert()["notAfter"])
    except OSError:
        return ("configured", "resolves"), ("blocked", "no valid certificate")


PROBES = {
    "OPENCODE_API_KEY": probe_opencode,
    "SANDCOVERY_API_KEY": probe_sandcovery,
    "CLOUDFLARE_DNS_API_TOKEN": probe_cloudflare,
}


def preflight(probe=False, host=""):
    """Return (check, status, detail) rows. The default makes no network call."""
    rows, values = [], {}
    for name in KEYRING:
        try:
            value = values[name] = lookup(name)
        except Unavailable as e:
            rows.append((name, "blocked", str(e)))
            continue
        if not value:
            rows.append((name, "later" if name in LATER else "missing", "not in the keyring"))
            continue
        fault = problem(name, value, values.get("RIPPLE_REVIEWERS", ""))
        if fault:
            rows.append((name, "blocked", fault))
        elif probe and name in PROBES:
            rows.append((name, *PROBES[name](value)))
        else:
            rows.append((name, "configured", "stored"))
    for name, when in confirmations().items():
        rows.append((name, "configured" if when else "blocked", f"confirmed {when}" if when else "owner has not confirmed: " + CONFIRM[name]))
    if not host:
        rows.append(("RIPPLE_HOST", "missing", "pass --host or set RIPPLE_HOST"))
    elif probe:
        dns, tls = probe_host(host)
        rows += [("dns " + host, *dns), ("tls " + host, *tls)]
    else:
        rows.append(("RIPPLE_HOST", "configured", host))
    if probe:
        code, _ = get("https://wellknown.network/api/v1/search?q=translate")
        rows.append(("wellknown search", "configured" if code == 200 else "blocked", f"anonymous search returned HTTP {code}"))
    return rows


def command_preflight(args):
    rows = preflight(args.probe, args.host)
    print(f"Ripple preflight, {datetime.datetime.now(datetime.timezone.utc):%Y-%m-%d %H:%M} UTC, {'free reads' if args.probe else 'offline'}\n")
    print("| Check | Status | Detail |\n|---|---|---|")
    for row in rows:
        print("| " + " | ".join(row) + " |")
    return 0 if all(status in ("configured", "later") for _, status, _ in rows) else 1


def command_run(args):
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command:
        raise SystemExit("run needs a command after --")
    confirmed = confirmations()
    env = {k: v for k, v in os.environ.items() if k not in KEYRING}
    for name in args.name:
        waiting = [c for c in GATES.get(name, []) if not confirmed[c]]
        if waiting:
            raise SystemExit(f"{name} withheld until the owner confirms: {', '.join(waiting)}")
        value = lookup(name)
        if not value:
            raise SystemExit(f"{name} is not in the keyring")
        fault = problem(name, value, lookup("RIPPLE_REVIEWERS") if name == "RIPPLE_MCP_TOKENS" else "")
        if fault:
            raise SystemExit(f"{name} is unusable: {fault}")
        env[name] = value
    try:
        os.execvpe(command[0], command, env)
    except OSError:
        raise SystemExit(f"cannot run {command[0]}") from None


def command_set(args):
    if secret_tool("lookup", *KEYRING[args.name]).stdout and not args.replace:
        raise SystemExit(f"{args.name} is already stored. Pass --replace to overwrite it.")
    value = getpass.getpass(f"{args.name}: ").strip()
    if not value:
        raise SystemExit("nothing entered")
    fault = problem(args.name, value, lookup("RIPPLE_REVIEWERS") if args.name == "RIPPLE_MCP_TOKENS" else "")
    if fault:
        raise SystemExit(f"{args.name} not stored: {fault}")
    store(args.name, value)
    print(f"stored {args.name}")


def command_generate(args):
    """Create reviewer passwords and assistant tokens. Never overwrite."""
    for name in ("RIPPLE_REVIEWERS", "RIPPLE_MCP_TOKENS"):
        if secret_tool("lookup", *KEYRING[name]).stdout:
            raise SystemExit(f"{name} is already stored. Use set --replace to rotate it.")
    if len(set(args.reviewer)) != len(args.reviewer) or not all(TOKEN.fullmatch(r) for r in args.reviewer):
        raise SystemExit("reviewer IDs must be unique and use letters, digits, period, underscore or hyphen")
    for name in ("RIPPLE_REVIEWERS", "RIPPLE_MCP_TOKENS"):
        store(name, json.dumps({r: secrets.token_hex(32) for r in args.reviewer}))
        print(f"stored {name} for {', '.join(args.reviewer)}")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(required=True)
    p = sub.add_parser("preflight", help="report readiness, offline unless --probe is given")
    p.add_argument("--probe", action="store_true", help="also make free, read-only provider calls")
    p.add_argument("--host", default=os.environ.get("RIPPLE_HOST", ""))
    p.set_defaults(func=command_preflight)
    p = sub.add_parser("run", help="run a command with only the named credentials")
    p.add_argument("name", nargs="+", choices=KEYRING, metavar="NAME")
    p.set_defaults(func=command_run, command=[])
    p = sub.add_parser("set", help="prompt for one credential and store it")
    p.add_argument("name", choices=KEYRING, metavar="NAME")
    p.add_argument("--replace", action="store_true")
    p.set_defaults(func=command_set)
    p = sub.add_parser("generate", help="create reviewer passwords and assistant tokens")
    p.add_argument("reviewer", nargs="+")
    p.set_defaults(func=command_generate)
    argv = list(sys.argv[1:] if argv is None else argv)
    command = []
    if argv[:1] == ["run"] and "--" in argv:
        split = argv.index("--")
        argv, command = argv[:split], argv[split:]
    args = parser.parse_args(argv)
    if command:
        args.command = command
    try:
        return args.func(args) or 0
    except Unavailable as e:
        raise SystemExit(f"keyring unavailable: {e}") from None


if __name__ == "__main__":
    sys.exit(main())
