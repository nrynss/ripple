"""Run against a local Docker daemon and disposable synthetic data only."""
import base64
import hashlib
import json
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def wait_for(probe):
    for _ in range(60):
        try:
            if probe():
                return
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.5)
    raise RuntimeError("timeout waiting for replay")


def verify(image, work):
    password = secrets.token_hex(24)
    credentials = work / "reviewers.json"
    credentials.write_text(json.dumps({"smoke": password}))
    # Only this disposable credential is world-readable inside the private
    # temporary directory. The image runs as uid 10001.
    credentials.chmod(0o444)
    cid = docker("run", "-d", "--rm", "--read-only", "--tmpfs", "/tmp",
                 "--mount", f"type=bind,src={credentials},dst=/run/secrets/reviewers.json,readonly",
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
