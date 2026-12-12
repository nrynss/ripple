# /// script
# requires-python = ">=3.11"
# dependencies = ["mcp==1.30.0"]
# ///
"""Independent loopback smoke test using disposable credentials and stores."""

import asyncio
import json
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile

import httpx
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client


async def probe(url, password, token):
    async with httpx.AsyncClient(base_url=url, trust_env=False, auth=("demo", password)) as ui:
        for _ in range(100):
            try:
                (await ui.get("/health")).raise_for_status()
                break
            except httpx.ConnectError:
                await asyncio.sleep(0.05)
        run = await ui.post("/api/runs", headers={"Idempotency-Key": "probe"})
        run_id = run.raise_for_status().json()["run_id"]
        (await ui.get(f"/api/runs/{run_id}/events")).raise_for_status()
        impact = (await ui.get("/api/impact")).raise_for_status().json()

    async with httpx.AsyncClient(
        headers={"Authorization": f"Bearer {token}"}, trust_env=False
    ) as http:
        async with streamable_http_client(url + "/mcp", http_client=http) as (r, w, _):
            async with ClientSession(r, w) as session:
                await session.initialize()
                tools = await session.list_tools()
                assert len(tools.tools) == 9
                result = await session.call_tool("get_impact_preview", {})
                assert not result.isError
                envelope = json.loads(result.content[0].text)
                assert envelope["mode"] == "replay"
                preview = envelope["result"]
                assert run_id == preview["run_id"] == impact["run_id"]
                assert preview["counts"] == impact["counts"]
                print("Nine tools. Matching run ID and counts.", preview["counts"])


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            address = "127.0.0.1:" + str(sock.getsockname()[1])
        password, token = secrets.token_hex(32), secrets.token_hex(32)
        service = subprocess.Popen(
            [Path(sys.argv[1]).resolve()],
            cwd=directory,
            env=dict(
                RIPPLE_ADDR=address,
                RIPPLE_MODE="replay",
                RIPPLE_TENANT="probe",
                RIPPLE_REVIEWERS=json.dumps({"demo": password}),
                RIPPLE_MCP_TOKENS=json.dumps({"demo": token}),
                RIPPLE_EVALUATOR=str(Path(sys.argv[2]).resolve()),
            ),
        )
        try:
            asyncio.run(probe("http://" + address, password, token))
        finally:
            service.terminate()
            service.wait(timeout=15)
