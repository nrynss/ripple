"""Exercise restart, interruption, backup and isolated restore locally.

Run against a local Docker daemon with disposable synthetic data only:
    python3 deploy/drill.py <image>

Named drill60 containers/volumes hold the data, run on loopback with
temporary credentials, and are removed in a finally block. The replay
preview normally finishes in tens of milliseconds, so both containers
are CPU-throttled (--cpus=0.1): that widens the in-flight window enough
for a pause/kill to land reproducibly without changing the image,
configuration or data.
"""
import base64
import hashlib
import json
import os
import secrets
import shutil
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

SRC_NAME = "drill60-a"
DST_NAME = "drill60-b"
SRC_VOL = "drill60-src"
DST_VOL = "drill60-dst"
EXPECTED_COUNTS = {"newly_eligible": 50, "unchanged": 149,
                   "unclear": 1, "losing_eligibility": 0}


def docker(*args, check=True):
    run = subprocess.run(["docker", *args], capture_output=True, text=True)
    if check and run.returncode:
        raise RuntimeError(f"docker {' '.join(args)} failed: {run.stderr.strip()}")
    return run


def dockero(*args):
    return docker(*args).stdout.strip()


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


def manifest(root):
    """Map relative path -> sha256 for every file below root, sorted."""
    result = {}
    total = 0
    for path in sorted(root.rglob("*")):
        if path.is_file():
            data = path.read_bytes()
            result[path.relative_to(root).as_posix()] = hashlib.sha256(data).hexdigest()
            total += len(data)
    return result, total


def manifest_hash(entries):
    text = "".join(f"{entries[name]}  {name}\n" for name in sorted(entries))
    return sha256_bytes(text.encode()), text


def logical_counts(data_dir, work, label):
    """Count operations tables in a host-side copy of a backup directory."""
    source = Path(data_dir) / "operations.sqlite"
    if not source.is_file():
        raise RuntimeError(f"operations.sqlite missing from {data_dir}")
    copy = work / f"logical-{label}.sqlite"
    shutil.copyfile(source, copy)
    for suffix in ("-wal", "-shm"):
        side = Path(str(source) + suffix)
        if side.is_file():
            shutil.copyfile(side, Path(str(copy) + suffix))
    counts = {}
    con = sqlite3.connect(f"file:{copy}?mode=ro", uri=True)
    try:
        tables = {row[0] for row in con.execute(
            "SELECT name FROM sqlite_master WHERE type='table'")}
        for table in ("runs", "decisions", "approvals", "preview_owners",
                      "jobs", "run_manifests", "outreach_drafts",
                      "extractions", "monitored_documents"):
            if table in tables:
                counts[table] = con.execute(
                    f'SELECT COUNT(*) FROM "{table}"').fetchone()[0]
        if "case_impacts" in tables:
            counts["holds_open"] = con.execute(
                "SELECT COUNT(*) FROM case_impacts "
                "WHERE hold_reason<>'' AND cleared_at IS NULL").fetchone()[0]
        else:
            counts["holds_open"] = None
    finally:
        con.close()
    return counts


def drill_names():
    containers = dockero("ps", "-a", "--format", "{{.Names}}").splitlines()
    volumes = dockero("volume", "ls", "--format", "{{.Name}}").splitlines()
    return ([n for n in containers if n in {SRC_NAME, DST_NAME}],
            [v for v in volumes if v in {SRC_VOL, DST_VOL}])


def cleanup_drill():
    removed = []
    containers, volumes = drill_names()
    for name in containers:
        docker("rm", "-f", name, check=False)
        removed.append(name)
    for volume in volumes:
        docker("volume", "rm", volume, check=False)
        removed.append(volume)
    return removed


class Client:
    def __init__(self, cid, password, token):
        self.cid = cid
        self.auth = base64.b64encode(f"smoke:{password}".encode()).decode()
        self.token = token
        self.address = ""
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        # A created (not yet started) container has no published port yet;
        # refresh() is called again after start in that case.
        try:
            self.refresh()
        except RuntimeError:
            self.address = ""

    def refresh(self):
        self.address = dockero("port", self.cid, "8080/tcp")

    def request(self, path, *, post=False, key=None, login=True, timeout=5):
        headers = {}
        if login:
            headers["Authorization"] = "Basic " + self.auth
        if post:
            headers["Idempotency-Key"] = key
        req = urllib.request.Request(
            "http://" + self.address + path,
            data=b"" if post else None, headers=headers)
        with self.opener.open(req, timeout=timeout) as res:
            return res.read()

    def ready(self):
        return json.loads(self.request("/health", login=False))["status"] == "ok"

    def wait_ready(self):
        for _ in range(120):
            try:
                if self.ready():
                    return
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.5)
        raise RuntimeError("timeout waiting for container health")

    def preview(self, key):
        return json.loads(self.request("/api/runs", post=True, key=key))

    def snapshot(self, run_id):
        return json.loads(self.request(f"/api/runs/{run_id}/snapshot"))

    def wait_snapshot(self, run_id, timeout=30):
        deadline = time.monotonic() + timeout
        snap = self.snapshot(run_id)
        while snap["status"] == "running" and time.monotonic() < deadline:
            time.sleep(0.05)
            snap = self.snapshot(run_id)
        return snap

    def check_mcp(self):
        req = urllib.request.Request(
            "http://" + self.address + "/mcp",
            data=b'{"jsonrpc":"2.0","id":1,"method":"tools/list"}',
            headers={"Accept": "application/json, text/event-stream",
                     "Content-Type": "application/json",
                     "Authorization": "Bearer " + self.token})
        with self.opener.open(req, timeout=5) as res:
            tools = {t["name"] for t in json.load(res)["result"]["tools"]}
        assert "explain_case" in tools, tools

    def check_anonymous_denied(self):
        try:
            self.request("/", login=False)
        except urllib.error.HTTPError as exc:
            assert exc.code == 401, exc.code
        else:
            raise RuntimeError("workspace is public")


def review_pointer(data):
    parsed = json.loads(data)
    candidate = parsed.get("candidate") or {}
    return {"status": parsed.get("status", ""),
            "candidate_commit": candidate.get("candidate_commit", ""),
            "branch": candidate.get("branch", "")}


def run_drill(image, work):
    timings = {}
    summary = {}

    password = secrets.token_hex(24)
    credentials = work / "reviewers.json"
    token = secrets.token_hex(32)
    tokens = work / "mcp-tokens.json"

    def write_secret(path, data):
        # Create 0600 first (no world-readable window), then widen to the
        # container-readable 0444 inside the private tempdir.
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as fh:
            fh.write(data)
        path.chmod(0o444)

    write_secret(credentials, json.dumps({"smoke": password}))
    write_secret(tokens, json.dumps({"smoke": token}))

    image_id = dockero("image", "inspect", "--format", "{{.Id}}", image)
    summary["image_id"] = image_id

    def container_args(volume, port):
        return ["--read-only", "--tmpfs", "/tmp", "--cpus=0.1",
                "--mount", f"type=bind,src={credentials},dst=/run/secrets/reviewers.json,readonly",
                "--mount", f"type=bind,src={tokens},dst=/run/secrets/mcp-tokens.json,readonly",
                "-e", "RIPPLE_SECRET_MODE=replay",
                "--mount", f"type=volume,src={volume},dst=/data",
                "-e", "RIPPLE_TENANT=smoke", "-e", "RIPPLE_MODE=replay",
                "-p", port]

    # Remove only leftovers from a previous drill run (exact drill names).
    removed = cleanup_drill()
    if removed:
        print(f"drill60 preclean removed: {','.join(sorted(removed))}", flush=True)
    containers, volumes = drill_names()
    assert not containers and not volumes, (containers, volumes)

    dockero("volume", "create", SRC_VOL)
    cid_a = dockero("run", "-d", "--name", SRC_NAME,
                    *container_args(SRC_VOL, "127.0.0.1::8080"), image_id)
    client_a = Client(cid_a, password, token)

    # Phase 1: authenticated preview on the source container.
    start = time.monotonic()
    client_a.wait_ready()
    client_a.check_anonymous_denied()
    client_a.check_mcp()
    eval_dir = work / "evaluator"
    eval_dir.mkdir()
    for name in ("ripple-eval", "ripple-eval.sha256"):
        docker("cp", f"{cid_a}:/opt/ripple/{name}", str(eval_dir))
    evaluator_sha = hashlib.sha256((eval_dir / "ripple-eval").read_bytes()).hexdigest()
    assert evaluator_sha == (eval_dir / "ripple-eval.sha256").read_text().split()[0]
    summary["evaluator_sha256"] = evaluator_sha

    preview = client_a.preview("drill-preview")
    run1 = preview["run_id"]
    snap1_obj = client_a.wait_snapshot(run1)
    assert snap1_obj["status"] == "done", snap1_obj
    assert snap1_obj["counts"] == EXPECTED_COUNTS, snap1_obj
    snap1 = client_a.request(f"/api/runs/{run1}/snapshot")
    diff1 = client_a.request("/api/diff")
    impact1 = json.loads(client_a.request("/api/impact"))
    assert impact1["counts"] == EXPECTED_COUNTS, impact1["counts"]
    review1 = client_a.request("/api/review")
    hashes1 = {"snapshot": sha256_bytes(snap1), "diff": sha256_bytes(diff1),
               "impact": sha256_bytes(client_a.request("/api/impact")),
               "review": sha256_bytes(review1)}
    timings["phase1_start_preview"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=1 seconds={timings['phase1_start_preview']} "
          f"run={run1} snapshot_sha256={hashes1['snapshot']} "
          f"diff_sha256={hashes1['diff']}", flush=True)

    # Phase 2: interrupt a run with pause + kill, restart, no duplicate work.
    start = time.monotonic()
    interrupted = None
    attempts = 0
    for attempt in range(1, 6):
        attempts = attempt
        key = "drill-interrupted" if attempt == 1 else f"drill-interrupted-{attempt}"
        got = client_a.preview(key)
        docker("pause", cid_a)
        docker("kill", cid_a)
        # The killed container may need a moment before it can start again.
        for _ in range(10):
            started = docker("start", cid_a, check=False)
            if started.returncode == 0:
                break
            time.sleep(0.5)
        else:
            raise RuntimeError("container would not restart after kill")
        client_a.refresh()
        client_a.wait_ready()
        snap = client_a.wait_snapshot(got["run_id"], timeout=15)
        print(f"drill60 interrupted attempt={attempt} status={snap['status']}",
              flush=True)
        if snap["status"] == "interrupted":
            interrupted = {"key": key, "run_id": got["run_id"]}
            break
        if snap["status"] != "done":
            raise RuntimeError(f"unexpected interrupted-attempt status {snap}")
    assert interrupted is not None, "no interrupted run after 5 attempts"

    # Re-posting the same key returns the same run; it stays interrupted
    # and its snapshot is byte-for-byte the same parsed payload (no
    # duplicate execution changed it).
    snap_before = client_a.snapshot(interrupted["run_id"])
    assert client_a.preview(interrupted["key"])["run_id"] == interrupted["run_id"]
    snap_after = client_a.snapshot(interrupted["run_id"])
    assert snap_after["status"] == "interrupted" and snap_after == snap_before, snap_after

    recovery = client_a.preview("drill-recovery")
    snap_rec = client_a.wait_snapshot(recovery["run_id"])
    assert snap_rec["status"] == "done", snap_rec
    assert snap_rec["counts"] == EXPECTED_COUNTS, snap_rec
    summary["interrupted"] = {**interrupted, "attempts": attempts,
                              "recovery_run_id": recovery["run_id"]}
    timings["phase2_interrupted_recovery"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=2 seconds={timings['phase2_interrupted_recovery']} "
          f"attempts={attempts} interrupted_run={interrupted['run_id']}", flush=True)

    # Pre-backup pointers: phase-1 run, latest impact (the recovery run).
    snap1_pre = client_a.request(f"/api/runs/{run1}/snapshot")
    assert snap1_pre == snap1, "phase-1 snapshot changed before backup"
    diff_pre = client_a.request("/api/diff")
    assert diff_pre == diff1, "diff changed before backup"
    impact_pre = client_a.request("/api/impact")
    review_pre = client_a.request("/api/review")
    pointer_pre = review_pointer(review_pre)
    assert pointer_pre == review_pointer(review1), (pointer_pre, review_pointer(review1))
    recovery_snap = client_a.request(f"/api/runs/{recovery['run_id']}/snapshot")
    interrupted_snap = client_a.request(f"/api/runs/{interrupted['run_id']}/snapshot")

    # Phase 3: consistent backup of the stopped source volume.
    start = time.monotonic()
    docker("stop", cid_a)
    backup = work / "backup"
    backup.mkdir()
    docker("cp", f"{cid_a}:/data/.", str(backup) + "/")
    entries, total_bytes = manifest(backup)
    mhash, _ = manifest_hash(entries)
    assert "operations.sqlite" in entries, sorted(entries)
    assert any(name == "policy.doltlite" or name.startswith("policy.doltlite/")
               for name in entries), sorted(entries)
    documents = [n for n in entries if n.startswith("documents/")]
    assert documents, sorted(entries)
    counts_backup = logical_counts(backup, work, "backup")
    assert counts_backup.get("approvals") == 0, counts_backup
    assert counts_backup.get("preview_owners", 0) >= 3, counts_backup
    summary["backup"] = {"files": len(entries), "bytes": total_bytes,
                         "manifest_sha256": mhash,
                         "documents_files": len(documents),
                         "top_level": sorted({n.split("/")[0] for n in entries}),
                         "db_counts": counts_backup}
    timings["phase3_backup"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=3 seconds={timings['phase3_backup']} files={len(entries)} "
          f"bytes={total_bytes} manifest_sha256={mhash}", flush=True)

    # Phase 4: byte-identical restore into an isolated container, then
    # authenticated comparisons. Ownership is restored to 10001 before
    # start because docker cp out of the source loses container ownership
    # on the host; the operations guide requires UID/GID 10001.
    start = time.monotonic()
    dockero("volume", "create", DST_VOL)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        free_port = sock.getsockname()[1]
    port_a = client_a.address.rsplit(":", 1)[-1]
    assert str(free_port) != port_a
    cid_b = dockero("create", "--name", DST_NAME,
                    *container_args(DST_VOL, f"127.0.0.1:{free_port}:8080"), image_id)
    client_b = Client(cid_b, password, token)
    docker("cp", str(backup) + "/.", f"{cid_b}:/data/")
    verify = work / "verify"
    verify.mkdir()
    docker("cp", f"{cid_b}:/data/.", str(verify) + "/")
    entries_verify, _ = manifest(verify)
    assert entries_verify == entries, "restored files differ from backup"
    counts_restored = logical_counts(verify, work, "restored")
    assert counts_restored == counts_backup, (counts_restored, counts_backup)
    summary["backup"]["restored_db_counts"] = counts_restored
    # A created container cannot exec, so a one-off helper running the
    # same image as root restores ownership on the fresh volume.
    docker("run", "--rm", "--user", "0:0",
           "--mount", f"type=volume,src={DST_VOL},dst=/data",
           "--entrypoint", "/usr/bin/chown", image_id,
           "-R", "10001:10001", "/data")
    docker("start", cid_b)
    owner = dockero("exec", "--user", "0:0", cid_b, "stat", "-c", "%u:%g",
                    "/data/operations.sqlite")
    assert owner == "10001:10001", owner
    client_b.refresh()
    client_b.wait_ready()
    client_b.check_anonymous_denied()
    client_b.check_mcp()
    assert client_b.request(f"/api/runs/{run1}/snapshot") == snap1
    assert client_b.request("/api/diff") == diff1
    restored_impact = json.loads(client_b.request("/api/impact"))
    assert restored_impact["counts"] == EXPECTED_COUNTS
    assert client_b.request("/api/impact") == impact_pre
    assert review_pointer(client_b.request("/api/review")) == pointer_pre
    assert client_b.request(
        f"/api/runs/{recovery['run_id']}/snapshot") == recovery_snap
    assert client_b.request(
        f"/api/runs/{interrupted['run_id']}/snapshot") == interrupted_snap
    assert json.loads(client_b.request(
        f"/api/runs/{interrupted['run_id']}/snapshot"))["status"] == "interrupted"
    timings["phase4_restore"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=4 seconds={timings['phase4_restore']} "
          f"byte_identical=true db_counts_equal=true", flush=True)

    # Phase 5: cleanup, verified by listing.
    start = time.monotonic()
    cleanup_drill()
    containers, volumes = drill_names()
    assert not containers and not volumes, (containers, volumes)
    timings["phase5_cleanup"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=5 seconds={timings['phase5_cleanup']} clean=true",
          flush=True)

    summary.update({
        "phase1_run_id": run1,
        "counts": EXPECTED_COUNTS,
        "hashes_phase1": hashes1,
        "hashes_prebackup": {
            "snapshot": sha256_bytes(snap1_pre),
            "diff": sha256_bytes(diff_pre),
            "impact": sha256_bytes(impact_pre),
            "review": sha256_bytes(review_pre),
        },
        "review_pointer": pointer_pre,
        "timings_seconds": timings,
        "cleanup_clean": True,
    })
    print("drill60 summary " + json.dumps(summary, sort_keys=True), flush=True)
    return summary


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run without Python optimizations")
    if len(sys.argv) != 2:
        raise SystemExit("usage: python3 deploy/drill.py <image>")
    exit_code = 0
    try:
        with tempfile.TemporaryDirectory() as tmp:
            run_drill(sys.argv[1], Path(tmp))
    except Exception as exc:  # cleanup below still runs; preserve failure
        print(f"drill60 failed: {exc}", file=sys.stderr, flush=True)
        exit_code = 1
    finally:
        # Idempotent scoped cleanup even when a phase failed.
        try:
            leftover_containers, leftover_volumes = drill_names()
            if leftover_containers or leftover_volumes:
                cleanup_drill()
                leftover_containers, leftover_volumes = drill_names()
            if leftover_containers or leftover_volumes:
                print("drill60 cleanup leftovers: "
                      f"{leftover_containers} {leftover_volumes}",
                      file=sys.stderr, flush=True)
                exit_code = 1
        except Exception as exc:
            print(f"drill60 cleanup check failed: {exc}",
                  file=sys.stderr, flush=True)
            exit_code = 1
    raise SystemExit(exit_code)
