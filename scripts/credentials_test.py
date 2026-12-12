"""Offline checks for credentials.py using a fake secret-tool on PATH."""
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest
import unittest.mock

SCRIPT = pathlib.Path(__file__).with_name("credentials.py")
sys.dont_write_bytecode = True
sys.path.insert(0, str(SCRIPT.parent))
import credentials  # noqa: E402

FAKE = f"""#!{sys.executable}
import json, os, pathlib, sys
path = pathlib.Path(os.environ["FAKE_KEYRING"])
if os.environ.get("FAKE_LOCKED"):
    sys.exit("secret-tool: locked")
data = json.loads(path.read_text())
args = sys.argv[2:]
if sys.argv[1] == "store":
    data[" ".join(args[2:])] = sys.stdin.read()
    path.write_text(json.dumps(data))
elif " ".join(args) in data:
    sys.stdout.write(data[" ".join(args)])
else:
    sys.exit(1)
"""
CANARY = "ak_canary_never_print_this_value"


class Credentials(unittest.TestCase):
    def setUp(self):
        stage = tempfile.TemporaryDirectory()
        self.addCleanup(stage.cleanup)
        self.dir = pathlib.Path(stage.name)
        self.ring = self.dir / "ring.json"
        self.ring.write_text("{}")
        tool = self.dir / "secret-tool"
        tool.write_text(FAKE)
        tool.chmod(0o755)
        self.confirm(None)
        self.env = {"PATH": f"{self.dir}:{os.environ['PATH']}", "FAKE_KEYRING": str(self.ring)}

    def confirm(self, when):
        (self.dir / "confirmations.json").write_text(json.dumps(dict.fromkeys(credentials.CONFIRM, when)))

    def put(self, name, value):
        data = json.loads(self.ring.read_text())
        data[" ".join(credentials.KEYRING[name])] = value
        self.ring.write_text(json.dumps(data))

    def call(self, *args, **env):
        code = ("import sys, pathlib; sys.dont_write_bytecode = True; sys.path.insert(0, sys.argv.pop(1)); import credentials; "
                "credentials.CONFIRMATIONS = pathlib.Path(sys.argv.pop(1)); sys.exit(credentials.main())")
        result = subprocess.run([sys.executable, "-c", code, str(SCRIPT.parent), str(self.dir / "confirmations.json"), *args],
                                env=self.env | env, text=True, capture_output=True, timeout=30)
        self.assertNotIn(CANARY, result.stderr)
        return result

    def test_missing_configuration_fails_preflight(self):
        result = self.call("preflight")
        self.assertEqual(result.returncode, 1)
        for name in credentials.KEYRING:
            self.assertIn(f"| {name} | {'later' if name in credentials.LATER else 'missing'} |", result.stdout)
        for name in credentials.CONFIRM:
            self.assertIn(f"| {name} | blocked |", result.stdout)

    def test_locked_keyring_is_blocked_not_missing(self):
        result = self.call("preflight", FAKE_LOCKED="1")
        self.assertEqual(result.returncode, 1)
        self.assertIn("| SANDCOVERY_API_KEY | blocked |", result.stdout)
        self.assertNotIn("| missing | not in the keyring", result.stdout)

    def test_ready_configuration_passes_without_printing_values(self):
        self.confirm("2026-12-12")
        self.put("OPENCODE_API_KEY", CANARY)
        self.put("SANDCOVERY_API_KEY", CANARY)
        self.put("CLOUDFLARE_DNS_API_TOKEN", CANARY)
        self.put("WELLKNOWN_API_KEY", "wk_" + CANARY)
        self.put("RIPPLE_DEPLOY_SSH", "root@host.test")
        generated = self.call("generate", "asha", "ravi")
        self.assertEqual(generated.returncode, 0, generated.stderr)
        result = self.call("preflight", "--host", "ripple.test")
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertNotIn(CANARY, result.stdout)
        for value in json.loads(self.ring.read_text()).values():
            self.assertNotIn(value, result.stdout + generated.stdout)

    def test_generate_matches_service_rules_and_never_overwrites(self):
        self.assertEqual(self.call("generate", "asha").returncode, 0)
        before = self.ring.read_text()
        self.assertNotEqual(self.call("generate", "asha").returncode, 0)
        self.assertEqual(self.ring.read_text(), before)

    def test_run_passes_only_named_credentials(self):
        self.put("RIPPLE_DEPLOY_SSH", "root@host.test")
        show = "import json, os; print(json.dumps(dict(os.environ)))"
        result = self.call("run", "RIPPLE_DEPLOY_SSH", "--", sys.executable, "-c", show, OPENCODE_API_KEY=CANARY)
        child = json.loads(result.stdout)
        self.assertEqual(child["RIPPLE_DEPLOY_SSH"], "root@host.test")
        self.assertNotIn("OPENCODE_API_KEY", child)

    def test_run_withholds_provider_keys_until_confirmed(self):
        self.put("SANDCOVERY_API_KEY", CANARY)
        args = ("run", "SANDCOVERY_API_KEY", "--", sys.executable, "-c", "print('started')")
        refused = self.call(*args)
        self.assertNotEqual(refused.returncode, 0)
        self.assertNotIn("started", refused.stdout)
        self.assertIn("sandcovery-sponsored-hours", refused.stderr)
        self.confirm("2026-12-12")
        self.assertEqual(self.call(*args).stdout, "started\n")

    def test_run_refuses_missing_and_malformed_values(self):
        args = ("run", "RIPPLE_REVIEWERS", "--", sys.executable, "-c", "print('started')")
        self.assertIn("not in the keyring", self.call(*args).stderr)
        self.put("RIPPLE_REVIEWERS", '{"asha":"short"}')
        result = self.call(*args)
        self.assertIn("unusable", result.stderr)
        self.assertEqual(result.stdout, "")

    def test_assistant_tokens_follow_service_rules(self):
        users = json.dumps({"asha": "p" * 40})
        for bad in ({"asha": "short"}, {"ravi": "t" * 40}, {"asha": "p" * 40}):
            self.assertTrue(credentials.problem("RIPPLE_MCP_TOKENS", json.dumps(bad), users))
        self.assertEqual(credentials.problem("RIPPLE_MCP_TOKENS", json.dumps({"asha": "t" * 40}), users), "")

    def test_probe_blocks_a_model_that_is_paid_or_trains(self):
        def model(price=0, training=False):
            return {"id": credentials.MODEL, "go": {"training": training},
                    "cost": {"text": {"input": {"price": price}, "output": {"price": price}}}}
        for listed, want in (([model()], "configured"), ([model(price=1)], "blocked"),
                             ([model(training=True)], "blocked"), ([{"id": credentials.MODEL}], "blocked"), ([], "blocked")):
            replies = [(200, {"usage": {"monthly": {"percent": 61}}}), (200, {"data": listed})]
            with unittest.mock.patch.object(credentials, "get", side_effect=replies):
                self.assertEqual(credentials.probe_opencode(CANARY)[0], want, listed)

    def test_checked_in_confirmations_are_valid(self):
        self.assertEqual(set(credentials.confirmations()), set(credentials.CONFIRM))


if __name__ == "__main__":
    unittest.main()
