"""Linux wizard smoke test. Run CFT_BINARY=/path/to/cftunnel python3 tests/access-only-wizard-smoke.py.

Build a temporary binary with go build -tags cftunnel_test_api -o <temporary-cli> .
Uses a fresh HOME, a mock API on loopback, and a temporary fake cloudflared.
No real Cloudflare credentials, public tunnels, or service changes are needed.
"""
import http.server
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import threading
import time


def test_wizard():
    fixture = runpy.run_path(str(Path(__file__).with_name("access-only-smoke.py")))
    selected, expect = fixture["selected"], fixture["expect"]
    account, token = fixture["ACCOUNT"], fixture["TOKEN"]
    apps, dns = fixture["apps"], fixture["dns"]

    api = http.server.ThreadingHTTPServer(("127.0.0.1", 0), fixture["FakeCloudflare"])
    threading.Thread(target=api.serve_forever, daemon=True).start()
    try:
        with tempfile.TemporaryDirectory(prefix="access-wizard-") as home:
            # Isolate the test even if a portable marker exists beside the original CLI.
            binary = shutil.copy2(fixture["BINARY"], Path(home, "cftunnel"))
            env = {
                "HOME": home,
                "PATH": os.defpath,
                "NO_PROXY": "127.0.0.1,localhost",
                "CLOUDFLARE_BASE_URL": f"http://127.0.0.1:{api.server_port}/",
                "CFTUNNEL_API_TOKEN": token,
                "CFTUNNEL_ACCOUNT_ID": account,
            }

            def cli(*args, ok=True):
                p = subprocess.run([binary, *args], cwd=home, env=env, capture_output=True,
                                   text=True, timeout=35, stdin=subprocess.DEVNULL)
                expect((p.returncode == 0) == ok, (args, p.returncode, p.stderr, p.stdout))
                expect(token not in p.stdout + p.stderr, "management credential in CLI output")

            cli("offline-test-build")
            config = Path(home, ".cftunnel")
            config.mkdir(mode=0o700)
            (config / "bin").mkdir(mode=0o700)
            connector = config / "bin" / "cloudflared"
            connector.write_text("""#!/bin/sh
set -eu
[ "$TUNNEL_TOKEN" = "fixture-tunnel-token" ]
[ -z "${CFTUNNEL_API_TOKEN:-}" ]
[ -z "${CFTUNNEL_ACCOUNT_ID:-}" ]
[ -z "${CLOUDFLARE_BASE_URL:-}" ]
[ "$*" = "tunnel --protocol http2 run" ]
touch "$HOME/healthy"
exec sleep 90
""", encoding="utf-8")
            connector.chmod(0o700)
            runtime = config / "cloud-runtime.json"
            allow = ["--allow-email", "alice@example.test", "--allow-email", "bob@example.test"]
            wiki_args = ["wizard", "--domain", "wiki.example.test", "--port", "8088", "--tunnel", "office"]
            try:
                cli(*wiki_args, ok=False)
                expect(not dns and not fixture["writes"] and not apps, "missing email caused writes")
                cli(*wiki_args, *allow)
                cfg = (config / "config.yml").read_text(encoding="utf-8")
                expect(token not in cfg and account not in cfg, "environment credentials persisted")
                for _ in range(40):
                    if Path(home, "healthy").exists():
                        break
                    time.sleep(0.05)
                expect(Path(home, "healthy").exists() and runtime.exists(), "fake connector failed")
                before = runtime.read_bytes()
                expect(len(dns) == 1 and len(apps) == 1, "expected one Access application and DNS record")
                policy = next(iter(apps.values()))["policies"][0]
                expect(len(policy["include"]) == 2, "repeated --allow-email did not set both selectors")
                wiki = selected("wiki.example.test")
                expect(wiki["service"] == "http://127.0.0.1:8088", wiki)
                cli("wizard", "--domain", "api.example.test", "--origin", "https://api.internal.test:8443", *allow[:2])
                other = selected("api.example.test")
                expect(other["service"] == "https://api.internal.test:8443", other)
                cli("route", "stop", "wiki")
                expect(selected("wiki.example.test")["service"] == "http_status:404", "stop did not close route")
                expect(selected("api.example.test") == other, "sibling changed")
                cli("route", "access", "wiki", *allow)
                expect(selected("wiki.example.test")["service"] == "http_status:404", "Access sync reopened route")
                cli("route", "start", "wiki")
                expect(selected("wiki.example.test") == wiki and selected("api.example.test") == other,
                       "wrong ingress after start")
                expect(runtime.read_bytes() == before and len(dns) == 2, "unexpected restart or DNS changes")
            finally:
                if runtime.exists():
                    cli("down")
            expect(not runtime.exists(), "connector not stopped")
    finally:
        api.shutdown()
        api.server_close()


if __name__ == "__main__":
    if not sys.platform.startswith("linux"):
        raise SystemExit("This fake-connector smoke test is Linux-only.")
    test_wizard()
    print("Wizard smoke passed: headless setup, credential handling, no process restart, stop/access/start.")
