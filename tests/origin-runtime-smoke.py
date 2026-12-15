"""Linux integration: remote origin config, list, foreground Ctrl+C, detached up.

Use: go build -tags cftunnel_test_api -o <temporary-cli> .
     CFT_BINARY=<temporary-cli> python3 tests/origin-runtime-smoke.py

Only synthetic APIs and a fake connector are used. Test builds must not be shipped.
"""
import http.server
import json
import os
from pathlib import Path
import runpy
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
from urllib.parse import urlsplit


def wait_until(fn, detail):
    deadline = time.monotonic() + 8
    while time.monotonic() < deadline:
        if fn():
            return
        time.sleep(.04)
    raise AssertionError(detail)


def run():
    fixture = runpy.run_path(str(Path(__file__).with_name("access-only-smoke.py")))
    selected, expect = fixture["selected"], fixture["expect"]
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), fixture["FakeCloudflare"]) as api:
        thread = threading.Thread(target=api.serve_forever, daemon=True)
        thread.start()
        try:
            with tempfile.TemporaryDirectory(prefix="cft-origin-run-") as home:
                binary = shutil.copy2(fixture["BINARY"], Path(home, "cftunnel"))
                token, account = fixture["TOKEN"], fixture["ACCOUNT"]
                env = {
                    "HOME": home, "PATH": os.defpath, "NO_PROXY": "127.0.0.1,localhost",
                    "CLOUDFLARE_BASE_URL": f"http://127.0.0.1:{api.server_port}/",
                    "CFTUNNEL_API_TOKEN": token, "CFTUNNEL_ACCOUNT_ID": account,
                }

                def cli(*args, ok=True):
                    proc = subprocess.run([binary, *args], cwd=home, env=env,
                                          stdin=subprocess.DEVNULL, capture_output=True,
                                          text=True, timeout=35)
                    expect((proc.returncode == 0) == ok,
                           (args, proc.returncode, proc.stdout, proc.stderr))
                    expect(token not in proc.stdout + proc.stderr, "credential in CLI output")
                    return proc.stdout

                cli("offline-test-build")
                data = Path(home, ".cftunnel")
                data.mkdir(mode=0o700)
                (data / "bin").mkdir(mode=0o700)
                connector = data / "bin" / "cloudflared"
                connector.write_text("""#!/bin/sh
set -eu
[ "$TUNNEL_TOKEN" = "fixture-tunnel-token" ]
[ -z "${CFTUNNEL_API_TOKEN:-}" ]
[ -z "${CLOUDFLARE_BASE_URL:-}" ]
[ "$*" = "tunnel --protocol http2 run" ]
echo "synthetic-connector-log"
echo $$ > "$HOME/connector.pid"
if [ -f "$HOME/fail-start" ]; then exit 9; fi
exec sleep 90
""", encoding="utf-8")
                connector.chmod(0o700)
                state_file = data / "cloud-runtime.json"
                pid_file = Path(home, "connector.pid")
                allow = ["--allow-email", "alice@example.test"]

                def status(running, **expected):
                    snapshot = json.loads(cli("list", "--json"))
                    expect(snapshot["scope"] == "local" and snapshot["running"] is running, snapshot)
                    rows = {row["name"]: row for row in snapshot["routes"]}
                    for name, value in expected.items():
                        r = rows[name]
                        expect((r["enabled"], r["running"], r["state"]) ==
                               (value != "disabled", value == "running", value), r)
                    if running:
                        expect(snapshot["pid"] == json.loads(state_file.read_text())["cloudflared_pid"],
                               "list did not report the live connector")
                    return rows

                def start_foreground():
                    proc = subprocess.Popen([binary, "up"], env=env, cwd=home,
                                            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                            stderr=subprocess.STDOUT, start_new_session=True, text=True)
                    try:
                        wait_until(lambda: proc.poll() is not None or
                                   (state_file.exists() and pid_file.exists()
                                    and pid_file.read_text().strip() ==
                                    str(json.loads(state_file.read_text())["cloudflared_pid"])),
                                   "no running foreground connector")
                        expect(proc.poll() is None, "up detached unexpectedly")
                        return proc
                    except BaseException:
                        if proc.poll() is None:
                            proc.terminate()
                        print(proc.communicate(timeout=12)[0], file=sys.stderr)
                        raise

                cli("create", "office")
                invalid = ["ftp://backend.example.test", "https://backend.example.test/extra",
                           "https://user@backend.example.test", "http://10.0.0.5:99999"]
                for url in invalid:
                    cli("add", "bad", "--domain", "bad.example.test", "--origin", url, *allow, ok=False)
                cli("add", "bad", "8888", "--domain", "bad.example.test",
                    "--origin", "https://backend.example.test", *allow, ok=False)
                expect(not fixture["apps"] and not fixture["writes"] and not fixture["dns"],
                       "invalid origin caused changes")

                targets = {"wiki": "https://backend.example.test:9443",
                           "v4": "http://192.0.2.16:8080",
                           "v6": "https://[2001:db8::42]:8443"}
                for name, url in targets.items():
                    cli("add", name, "--domain", name + ".example.test", "--origin", url, *allow)
                    entry = selected(name + ".example.test")
                    opts = entry["originRequest"]
                    expect(entry["service"] == url and opts["access"]["required"], entry)
                    expect(opts.get("httpHostHeader") == urlsplit(url).netloc, opts)
                    expect(not opts.get("noTLSVerify"), "certificate verification disabled")
                status(False, wiki="stopped", v4="stopped", v6="stopped")
                expect("未运行" in cli("list"), "no stopped label")
                cli("down", "v6")
                cli("up", "v6", "-d", ok=False)
                status(False, v6="disabled")
                cli("up", "v6")
                status(False, v6="stopped")
                proc = None
                try:
                    proc = start_foreground()
                    status(True, wiki="running", v4="running", v6="running")
                    before = state_file.read_bytes()
                    cli("up", "-d", ok=False)
                    cli("down", "wiki")
                    rows = status(True, wiki="disabled", v4="running", v6="running")
                    expect("已停用" in cli("list"), rows)
                    expect(selected("wiki.example.test")["service"] == "http_status:404", rows)
                    cli("up", "wiki")
                    expect(state_file.read_bytes() == before, "route toggle restarted the tunnel")
                    expect(selected("wiki.example.test")["service"] == targets["wiki"], targets)
                    # Ctrl+C from a terminal is delivered to the foreground process group.
                    os.killpg(proc.pid, signal.SIGINT)
                    log = proc.communicate(timeout=12)[0]
                    expect(proc.returncode == 0 and "synthetic-connector-log" in log, (proc.returncode, log))
                    expect(not state_file.exists(), "runtime state survived Ctrl+C")
                    status(False, wiki="stopped")

                    proc = start_foreground()
                    cli("down")
                    log = proc.communicate(timeout=12)[0]
                    expect(proc.returncode == 0 and not state_file.exists(), (proc.returncode, log))
                    cli("up", "-d")
                    status(True, wiki="running")
                    cli("down")
                    status(False, wiki="stopped")
                    cli("up", "--detach")
                    status(True, v4="running")
                    cli("down")
                    Path(home, "fail-start").touch()
                    cli("up", ok=False)
                    expect(not state_file.exists(), "failed child left runtime state")
                finally:
                    if state_file.exists():
                        cli("down")
                    if proc is not None and proc.poll() is None:
                        proc.terminate()
                        proc.wait(timeout=12)
        finally:
            api.shutdown()
            thread.join(timeout=3)


if __name__ == "__main__":
    if not sys.platform.startswith("linux"):
        raise SystemExit("This integration test uses Linux process groups.")
    run()
    print("Origin/runtime smoke passed: three remote origin formats, list, foreground Ctrl+C, "
          "separate down, both detach flags, child failure and per-route isolation.")
