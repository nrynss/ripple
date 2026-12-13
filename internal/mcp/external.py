# /// script
# requires-python = ">=3.11"
# dependencies = ["mcp==1.30.0"]
# ///
"""Opt-in Wellknown and authenticated replay check. Pipe disposable credentials
as one JSON object on stdin. The operator provisions and revokes both reviewers.
"""

import asyncio
from contextlib import asynccontextmanager
from datetime import datetime, timedelta, timezone
import hashlib
from importlib.metadata import version
import json
import logging
import re
import secrets
import sys

import httpx
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client


ORIGIN = "https://ripple.nryn.dev"
HANDLE = "ripple-policy-review"
RECORD = "ag_ftgdcgyud2bd"
EXPECTED = {
    "list_monitored_schemes", "check_for_updates", "list_pending_amendments",
    "get_amendment_diff", "get_impact_preview", "explain_case",
    "list_stale_decisions", "draft_outreach", "get_policy_history",
}
COUNTS = dict(newly_eligible=50, unchanged=149, unclear=1, losing_eligibility=0)
DENIED = "unavailable for this reviewer"
LIMITED = "retry after the rate limit"


def require(condition):
    if not condition:
        raise ValueError("probe check failed")


def stage(message):
    # Never include exception details, request values or provider messages.
    print(message, flush=True)


async def reject_redirect(response):
    # The SDK can follow same-origin redirects independently of httpx.
    require(not response.is_redirect)


def client(**kwargs):
    return httpx.AsyncClient(trust_env=False, follow_redirects=False, timeout=20,
                             event_hooks={"response": [reject_redirect]}, **kwargs)


async def discover():
    stage("Checking Wellknown search, identity, availability, TLS and Bearer access")
    async with client(base_url="https://wellknown.network/api/v1/") as directory:
        result = await directory.get("search", params={"q": HANDLE, "protocol": "mcp", "limit": 5})
        record, = [r for r in result.raise_for_status().json()["results"] if r["handle"] == HANDLE]
        url = record["primaryEndpointUrl"]
        require(record["id"] == RECORD and record["status"] == "live"
                and "mcp" in record["protocols"] and url == ORIGIN + "/mcp")
        status = (await directory.get(f"agents/{HANDLE}/status")).raise_for_status().json()
        age = datetime.now(timezone.utc) - datetime.fromisoformat(status["lastOkAt"])
        require(status["id"] == RECORD and status["handle"] == HANDLE
                and status["status"] == "live" and timedelta() <= age <= timedelta(days=1))
        endpoint, = [e for e in status["endpoints"] if e["url"] == url]
        require(endpoint["type"] == "mcp_streamable_http" and endpoint["tls"]["chainValid"] is True
                and endpoint["tls"]["hostMatches"] is True and endpoint["auth"]["authRequired"] is True
                and endpoint["auth"]["scheme"].lower() == "bearer")
        return url.removesuffix("/mcp")


@asynccontextmanager
async def assistant(origin, token):
    async with client(headers={"Authorization": "Bearer " + token}) as http:
        async with streamable_http_client(origin + "/mcp", http_client=http) as (read, write, _):
            async with ClientSession(read, write) as session:
                await session.initialize()
                yield session


async def call(session, name, args=None, error=None):
    reply = await session.call_tool(name, args or {})
    block, = reply.content
    if error:
        require(reply.isError and block.text == error)
        return
    require(not reply.isError)
    envelope = json.loads(block.text)
    require(envelope["mode"] == "replay")
    return envelope["result"]


async def browser(origin, credentials):
    # Use the same endpoints that supply the Impact screen.
    auth = (credentials["user"], credentials["password"])
    async with client(base_url=origin, auth=auth) as ui:
        state = (await ui.get("/api/workspace")).raise_for_status().json()
        require(state["mode"] == "replay" and state["approved"] is False)
        response = await ui.post("/api/runs", headers={"Idempotency-Key": "external-replay-check"})
        run = response.raise_for_status().json()["run_id"]
        require(re.fullmatch(r"[A-Za-z0-9_-]+", run))
        base = f"/api/runs/{run}"
        (await ui.get(base + "/events")).raise_for_status()
        impact = (await ui.get("/api/impact")).raise_for_status().json()
        detail = (await ui.get(base + "/cases/SYN-003")).raise_for_status().json()
        require(run == impact["run_id"] == detail["run_id"] and not impact["active"])
        require(impact["counts"] == COUNTS and detail["id"] == "SYN-003"
                and detail["group"] == "newly_eligible")
        require(detail["old"]["verdict"] == "ineligible" and detail["new"]["verdict"] == "eligible")
        return impact, detail


def fingerprint(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def compare(impact, detail, preview, explanation):
    require(impact["run_id"] == preview["run_id"] == explanation["run_id"])
    require(impact["counts"] == preview["counts"] and preview["active"] is False)
    require(explanation["case"]["id"] == detail["id"] and explanation["case"]["group"] == detail["group"])
    require("date_of_birth" not in explanation and detail["date_of_birth"] not in json.dumps(explanation))
    fields = ("old", "new", "old_evidence", "new_evidence")
    for side in ("old", "new"):
        require(detail[side]["trace"] and detail[side + "_evidence"])
    require(all(detail[k] == explanation[k] for k in fields))
    for label, summary, case in (("UI", impact, detail), ("MCP", preview, explanation)):
        stage(f"{label} run SHA-256 {fingerprint(summary['run_id'])}")
        stage(f"{label} counts {json.dumps(summary['counts'], sort_keys=True)}")
        stage(f"{label} decision and citation SHA-256 {fingerprint({k: case[k] for k in fields})}")


async def probe(origin, credentials):
    require(origin == ORIGIN or re.fullmatch(r"http://127\.0\.0\.1:[0-9]+", origin))
    require(credentials["token"] != credentials["other_token"])
    stage("Checking anonymous and invalid Bearer denial")
    async with client(base_url=origin) as anon:
        for headers in ({}, {"Authorization": "Bearer " + secrets.token_hex(32)}):
            response = await anon.post("/mcp", headers=headers, json={"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
            require(response.status_code == 401 and response.headers["www-authenticate"].startswith("Bearer "))
    stage("Reading unapproved browser preview")
    impact, detail = await browser(origin, credentials)
    stage("Checking both SDK sessions and exact tool set")
    async with assistant(origin, credentials["token"]) as owner, assistant(origin, credentials["other_token"]) as other:
        for session in (owner, other):
            tools = await session.list_tools()
            require(not tools.nextCursor and len(tools.tools) == 9 and {t.name for t in tools.tools} == EXPECTED)
        stage("Nine tools " + ", ".join(sorted(EXPECTED)))
        args = {"run_id": impact["run_id"], "case_id": detail["id"]}
        preview = await call(owner, "get_impact_preview")
        explanation = await call(owner, "explain_case", args)
        compare(impact, detail, preview, explanation)
        stage("Checking reviewer isolation")
        await call(other, "get_impact_preview", error=DENIED)
        await call(other, "explain_case", args, DENIED)
        stage("Checking refresh and per-reviewer limits")
        await call(owner, "check_for_updates")
        await call(owner, "check_for_updates", error=LIMITED)
        await call(other, "check_for_updates")
        # An unapproved run has no active decision. Exercise the limiter
        # on a refused attempt without approving or modifying any case.
        stage("Checking rejected draft and per-reviewer limits")
        draft = dict(args, decision_id="no-active-decision")
        await call(owner, "draft_outreach", draft, DENIED)
        await call(owner, "draft_outreach", draft, LIMITED)
        await call(other, "draft_outreach", draft, DENIED)
    stage("Passed. No approval, clearance or delivery requested.")


async def main():
    async with asyncio.timeout(150):
        stage(f"Python {sys.version.split()[0]}, MCP {version('mcp')}, {datetime.now(timezone.utc).isoformat()}")
        origin = await discover()
        await probe(origin, json.load(sys.stdin))


if __name__ == "__main__":
    if sys.argv[1:] != ["--live"] or sys.stdin.isatty():
        sys.exit("Run with --live and pipe temporary reviewer credentials on stdin.")
    logging.disable(logging.CRITICAL)
    try:
        asyncio.run(main())
    except Exception:
        sys.exit("External check failed at the last reported stage. Revoke temporary credentials.")
