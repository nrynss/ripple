"""Exercise restart, interruption, backup and isolated restore locally.

Run against a local Docker daemon with disposable synthetic data only:
    python3 deploy/drill.py <image>

Uniquely labelled drill60 containers/volumes hold the data, run on loopback with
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
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

RUN = secrets.token_hex(16)
LABEL = "ripple.drill60=" + RUN
SRC_NAME = f"drill60-{RUN}-a"
DST_NAME = f"drill60-{RUN}-b"
SRC_VOL = f"drill60-{RUN}-src"
DST_VOL = f"drill60-{RUN}-dst"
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


def logical_counts(data_dir, work, label, approved):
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
                      "extractions", "monitored_documents", "case_impacts",
                      "activation_intents", "active_policies"):
            if table in tables:
                counts[table] = con.execute(
                    f'SELECT COUNT(*) FROM "{table}"').fetchone()[0]
        counts["holds_open"] = con.execute(
            "SELECT COUNT(*) FROM case_impacts "
            "WHERE hold_reason<>'' AND cleared_at IS NULL").fetchone()[0]
        for table, count in {"decisions": 400, "case_impacts": 200,
                             "holds_open": 51, "approvals": 1,
                             "active_policies": 1, "activation_intents": 1}.items():
            assert counts.get(table) == count, counts
        active = con.execute("""
            SELECT p.active_commit, a.run_id FROM active_policies p
            JOIN approvals a ON p.approval_id=a.id AND p.active_commit=a.merged_commit
            JOIN activation_intents i ON a.id=i.approval_id AND p.scheme=i.scheme
            JOIN runs r ON r.id=a.run_id AND r.candidate_commit=p.active_commit
            JOIN run_manifests m ON m.run_id=r.id
            WHERE p.scheme='pmjay' AND a.status='active' AND r.status='verified'
                AND r.cleanup_status='destroyed' AND m.report_json IS NOT NULL
        """).fetchall()
        assert active == [(approved["merged_commit"], approved["run_id"])], active
        # Compare actual rows, including the manifest bindings, across boot.
        h = hashlib.sha256()
        for table in ("approvals", "activation_intents", "active_policies",
                      "run_manifests", "decisions", "case_impacts"):
            for row in con.execute(f'SELECT * FROM "{table}" ORDER BY 1'):
                h.update(repr(row).encode())
        counts["state_sha256"] = h.hexdigest()
    finally:
        con.close()
    return counts


def drill_resources():
    # The helper container carries this label too, even if docker run fails.
    selector = ("--filter", f"label={LABEL}")
    containers = dockero("ps", "-aq", "--no-trunc", *selector).splitlines()
    volumes = dockero("volume", "ls", "-q", *selector).splitlines()
    return containers, volumes


def create_volume(name):
    # Docker can return an existing volume without applying the requested
    # label. Never mount it until we know this invocation owns it.
    dockero("volume", "create", "--label", LABEL, name)
    if name not in drill_resources()[1]:
        raise RuntimeError("drill volume is not owned by this invocation")


def cleanup_drill():
    containers, volumes = drill_resources()
    for cid in containers:
        docker("rm", "-f", cid, check=False)
    for volume in volumes:
        if volume in {SRC_VOL, DST_VOL} and volume in drill_resources()[1]:
            docker("volume", "rm", volume, check=False)
    if any(drill_resources()):
        raise RuntimeError(f"drill cleanup incomplete for {LABEL}")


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

    def request(self, path, *, post=False, key=None, login=True, timeout=5, body=None):
        headers = {}
        if login:
            headers["Authorization"] = "Basic " + self.auth
        if post:
            headers["Idempotency-Key"] = key
        data = b"" if post else None
        if body is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(body).encode()
        req = urllib.request.Request(
            "http://" + self.address + path, data=data, headers=headers)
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

    def approve(self, run_id):
        review = json.loads(self.request("/api/review"))
        assert review["status"] == "pending" and review["latest"] == run_id
        body = {k: review["candidate"][k]
                for k in ("branch", "base_commit", "candidate_commit")}
        body["run_id"] = run_id
        result = json.loads(self.request("/api/approve", post=True,
                                         key="drill-approve", body=body, timeout=30))
        assert result["status"] == "active" and result["run_id"] == run_id
        assert result["merged_commit"] == body["candidate_commit"]
        return result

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

    def container_args(volume):
        return ["--label", LABEL, "--read-only", "--tmpfs", "/tmp", "--cpus=0.1",
                "--mount", f"type=bind,src={credentials},dst=/run/secrets/reviewers.json,readonly",
                "--mount", f"type=bind,src={tokens},dst=/run/secrets/mcp-tokens.json,readonly",
                "-e", "RIPPLE_SECRET_MODE=replay",
                "--mount", f"type=volume,src={volume},dst=/data",
                "-e", "RIPPLE_TENANT=smoke", "-e", "RIPPLE_MODE=replay",
                "-p", "127.0.0.1::8080"]

    create_volume(SRC_VOL)
    cid_a = dockero("run", "-d", "--name", SRC_NAME,
                    *container_args(SRC_VOL), image_id)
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
    # and its snapshot is byte-for-byte the same payload (no
    # duplicate execution changed it).
    snap_path = f"/api/runs/{interrupted['run_id']}/snapshot"
    snap_before = client_a.request(snap_path)
    assert client_a.preview(interrupted["key"])["run_id"] == interrupted["run_id"]
    snap_after = client_a.request(snap_path)
    assert json.loads(snap_after)["status"] == "interrupted" and snap_after == snap_before, snap_after

    recovery = client_a.preview("drill-recovery")
    snap_rec = client_a.wait_snapshot(recovery["run_id"])
    assert snap_rec["status"] == "done", snap_rec
    assert snap_rec["counts"] == EXPECTED_COUNTS, snap_rec
    summary["interrupted"] = {**interrupted, "attempts": attempts,
                              "recovery_run_id": recovery["run_id"]}
    timings["phase2_interrupted_recovery"] = round(time.monotonic() - start, 3)
    print(f"drill60 phase=2 seconds={timings['phase2_interrupted_recovery']} "
          f"attempts={attempts} interrupted_run={interrupted['run_id']}", flush=True)

    # Approve only the disposable recovery run, then check both the API
    # and stored approval, decisions, holds and manifests across restart.
    start = time.monotonic()
    approved = client_a.approve(recovery["run_id"])
    review_pre = client_a.request("/api/review")
    pointer_pre = review_pointer(review_pre)
    assert pointer_pre["status"] == "active"
    assert pointer_pre["candidate_commit"] == approved["merged_commit"]
    impact_pre = client_a.request("/api/impact")
    impact = json.loads(impact_pre)
    assert impact["active"] and impact["run_id"] == recovery["run_id"]
    assert len(impact["cases"]) == 200 and impact["counts"] == EXPECTED_COUNTS
    assert sum(row["held"] for row in impact["cases"]) == 51
    docker("stop", cid_a)
    checkpoint = work / "checkpoint"
    checkpoint.mkdir()
    docker("cp", f"{cid_a}:/data/.", str(checkpoint) + "/")
    counts_before = logical_counts(checkpoint, work, "checkpoint", approved)
    docker("start", cid_a)
    client_a.refresh()
    client_a.wait_ready()
    assert client_a.request("/api/review") == review_pre
    assert client_a.request("/api/impact") == impact_pre
    timings["approval_restart"] = round(time.monotonic() - start, 3)

    # Pre-backup pointers: phase-1 run, latest impact (the recovery run).
    snap1_pre = client_a.request(f"/api/runs/{run1}/snapshot")
    assert snap1_pre == snap1, "phase-1 snapshot changed before backup"
    diff_pre = client_a.request("/api/diff")
    assert diff_pre == diff1, "diff changed before backup"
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
    counts_backup = logical_counts(backup, work, "backup", approved)
    assert counts_backup == counts_before, (counts_backup, counts_before)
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
    create_volume(DST_VOL)
    cid_b = dockero("create", "--name", DST_NAME,
                    *container_args(DST_VOL), image_id)
    client_b = Client(cid_b, password, token)
    docker("cp", str(backup) + "/.", f"{cid_b}:/data/")
    verify = work / "verify"
    verify.mkdir()
    docker("cp", f"{cid_b}:/data/.", str(verify) + "/")
    entries_verify, _ = manifest(verify)
    assert entries_verify == entries, "restored files differ from backup"
    counts_restored = logical_counts(verify, work, "restored", approved)
    assert counts_restored == counts_backup, (counts_restored, counts_backup)
    summary["backup"]["restored_db_counts"] = counts_restored
    # A created container cannot exec, so a one-off helper running the
    # same image as root restores ownership on the fresh volume.
    docker("run", "--rm", "--label", LABEL, "--user", "0:0",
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
    assert client_b.request("/api/review") == review_pre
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
    with tempfile.TemporaryDirectory() as tmp:
        try:
            run_drill(sys.argv[1], Path(tmp))
        finally:
            cleanup_drill()
