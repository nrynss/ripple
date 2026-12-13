"""Run against a local Docker daemon and disposable synthetic data only."""
import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def docker(*args, env=None):
    return subprocess.check_output(["docker", *args], text=True, env=env).strip()


def wait_for(probe):
    for _ in range(60):
        try:
            if probe():
                return
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.5)
    raise RuntimeError("timeout waiting for replay")


def check_compose(image, work):
    base = Path(__file__).resolve().parent
    options = ["compose", "-p", "smoke", "-f", str(base / "compose.yaml")]
    for mode in ("replay", "live"):
        env = dict(os.environ, RIPPLE_IMAGE=image, RIPPLE_HOST="smoke.invalid",
                   RIPPLE_MODE=mode, RIPPLE_TENANT="smoke", TRAEFIK_NETWORK="smoke",
                   RIPPLE_REVIEWERS_FILE=str(work / "reviewers.json"),
                   RIPPLE_MCP_TOKENS_FILE=str(work / "mcp-tokens.json"),
                   OPENCODE_API_KEY_FILE=str(work / "opencode"),
                   SANDCOVERY_API_KEY_FILE=str(work / "sandcovery"))
        if mode == "live":
            options.extend(["-f", str(base / "live.yaml")])
        config = json.loads(docker(*options, "--env-file", "/dev/null",
                                   "config", "--format", "json", env=env))
        service = config["services"]["ripple"]
        assert service["environment"] == {"RIPPLE_MODE": mode, "RIPPLE_SECRET_MODE": mode,
                                          "RIPPLE_TENANT": "smoke"}
        assert service["labels"]["traefik.http.routers.ripple.tls.certresolver"] == "letsencrypt"
        assert not service.get("ports")
        volume = "state" if mode == "replay" else "live_state"
        assert [(v["source"], v["target"]) for v in service["volumes"]] == [(volume, "/data")]
        targets = {"reviewers.json", "mcp-tokens.json"}
        if mode == "live":
            targets.update({"opencode", "sandcovery"})
        assert {s["target"] for s in service["secrets"]} == targets


def verify(image, work):
    password = secrets.token_hex(24)
    credentials = work / "reviewers.json"
    credentials.write_text(json.dumps({"smoke": password}))
    token = secrets.token_hex(32)
    tokens = work / "mcp-tokens.json"
    tokens.write_text(json.dumps({"smoke": token}))
    # Only disposable credentials are world-readable inside the private
    # temporary directory. The image runs as uid 10001.
    credentials.chmod(0o444)
    tokens.chmod(0o444)
    check_compose(image, work)
    cid = docker("run", "-d", "--rm", "--read-only", "--tmpfs", "/tmp",
                 "--mount", f"type=bind,src={credentials},dst=/run/secrets/reviewers.json,readonly",
                 "--mount", f"type=bind,src={tokens},dst=/run/secrets/mcp-tokens.json,readonly",
                 "-e", "RIPPLE_SECRET_MODE=replay",
                 "--mount", "type=volume,dst=/data", "-e", "RIPPLE_TENANT=smoke", "-e", "RIPPLE_MODE=replay",
                 "-p", "127.0.0.1::8080", image)
    try:
        address = docker("port", cid, "8080/tcp")
        auth = base64.b64encode(f"smoke:{password}".encode()).decode()
        client = urllib.request.build_opener(urllib.request.ProxyHandler({}))

        def request(path, *, post=False, login=True):
            req = urllib.request.Request("http://" + address + path, data=b"" if post else None)
            if login:
                req.add_header("Authorization", "Basic " + auth)
            if post:
                req.add_header("Idempotency-Key", "smoke-preview")
            with client.open(req, timeout=3) as res:
                return res.read()

        def ready():
            return json.loads(request("/health", login=False))["status"] == "ok"

        wait_for(ready)
        docker("exec", cid, "test", "-s", "/etc/ssl/certs/ca-certificates.crt")
        req = urllib.request.Request("http://" + address + "/mcp",
                                     data=b'{"jsonrpc":"2.0","id":1,"method":"tools/list"}',
                                     headers={"Accept": "application/json, text/event-stream",
                                              "Content-Type": "application/json",
                                              "Authorization": "Bearer " + token})
        with client.open(req, timeout=3) as res:
            assert "explain_case" in {t["name"] for t in json.load(res)["result"]["tools"]}
        try:
            request("/", login=False)
        except urllib.error.HTTPError as exc:
            assert exc.code == 401
        else:
            raise RuntimeError("workspace is public")
        assert b"/assets/" in request("/")
        preview = json.loads(request("/api/runs", post=True))
        path = "/api/runs/" + preview["run_id"] + "/snapshot"
        wait_for(lambda: json.loads(request(path))["status"] == "done")
        before = json.loads(request(path))
        assert before["mode"] == "replay"
        assert before["counts"] == {"newly_eligible": 50, "unchanged": 149,
                                     "unclear": 1, "losing_eligibility": 0}
        diff = request("/api/diff")
        docker("restart", cid)
        address = docker("port", cid, "8080/tcp")
        wait_for(ready)
        assert json.loads(request(path)) == before
        assert request("/api/diff") == diff
        assert json.loads(request("/api/runs", post=True)) == preview
        for name in ("ripple-eval", "ripple-eval.sha256"):
            docker("cp", f"{cid}:/opt/ripple/{name}", str(work))
        digest = hashlib.sha256((work / "ripple-eval").read_bytes()).hexdigest()
        assert digest == (work / "ripple-eval.sha256").read_text().split()[0]
        print("Replay, authentication, restart and evaluator SHA-256 passed", digest)
    finally:
        docker("stop", cid)


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run without Python optimizations")
    with tempfile.TemporaryDirectory() as tmp:
        verify(sys.argv[1], Path(tmp))
