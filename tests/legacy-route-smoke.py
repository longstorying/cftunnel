"""Linux CLI regression for three enabled legacy routes without Access metadata.

Build: go build -tags cftunnel_test_api -o <temporary-cli> .
Run: CFT_BINARY=<temporary-cli> python3 tests/legacy-route-smoke.py
The test binary is restricted to a local fake API. Never distribute it.
"""
import http.server
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import threading


spec = importlib.util.spec_from_file_location("fake_cf", Path(__file__).with_name("access-only-smoke.py"))
fake = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fake)
expect = fake.expect


def exercise(home, port):
    binary = shutil.copy2(fake.BINARY, home / "cftunnel")
    secret = "fixture-only-connector-token"
    env = {"HOME": str(home), "PATH": os.defpath, "NO_PROXY": "127.0.0.1",
           "CLOUDFLARE_BASE_URL": f"http://127.0.0.1:{port}/",
           "CFTUNNEL_API_TOKEN": fake.TOKEN, "CFTUNNEL_ACCOUNT_ID": fake.ACCOUNT}

    def cli(*args, ok=True):
        p = subprocess.run([binary, *args], cwd=home, env=env, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, timeout=25)
        output = p.stdout + p.stderr
        expect(fake.TOKEN not in output and secret not in output, "secret printed by CLI")
        expect((p.returncode == 0) == ok, (args, p.returncode, output))
        return p.stdout

    cli("offline-test-build")
    config = home / ".cftunnel" / "config.yml"
    config.parent.mkdir(mode=0o700)
    routes = [{"name": name, "hostname": name + ".example.test",
               "service": f"http://localhost:{8091 + i}", "zone_id": fake.ZONE,
               "dns_record_id": f"{i + 1:032x}"}
              for i, name in enumerate(("swagger", "doc", "idea-mcp1"))]
    for r in routes:
        fake.dns[r["hostname"]] = {"id": r["dns_record_id"], "name": r["hostname"],
                                   "type": "CNAME", "content": fake.TUNNEL + ".cfargotunnel.com"}
    original_dns = json.dumps(fake.dns, sort_keys=True)
    config.write_text(json.dumps({"version": 2, "tunnel": {"id": fake.TUNNEL, "token": secret},
                                  "routes": routes}), encoding="utf-8")
    config.chmod(0o600)

    def check_states(states, protected):
        listing = json.loads(cli("list", "--json"))
        status = json.loads(cli("status", "--json"))["cloud"]
        for view in (listing, status):
            expect(view["running"] is False and view["state"] == "stopped", view)
            expect(len(view["routes"]) == len(routes), view)
            for i, row in enumerate(view["routes"]):
                expect(row["name"] == routes[i]["name"] and row["service"] == routes[i]["service"], row)
                expect(row["enabled"] == (states[i] != "disabled"), row)
                expect(row["auth_mode"] == ("access" if i < protected else "unconfigured"), row)
        expect([row["state"] for row in listing["routes"]] == states, listing)
        expect(all(not row["running"] for row in listing["routes"]), listing)

    def check_ingress(active):
        expect(len(fake.writes[-1]) == 4 and fake.writes[-1][-1]["service"] == "http_status:404",
               fake.writes[-1])
        for i, r in enumerate(routes):
            rule = fake.selected(r["hostname"])
            if i < active:
                app = next(a for a in fake.apps.values() if a["domain"] == r["hostname"])
                expect(rule["service"] == r["service"] and rule["originRequest"]["access"] ==
                       {"required": True, "teamName": "fixture", "audTag": [app["aud"]]}, rule)
            else:
                expect(rule["service"] == "http_status:404", rule)
        expect(json.dumps(fake.dns, sort_keys=True) == original_dns, "migration edited DNS")
        expect(fake.TOKEN not in config.read_text(), "environment credential persisted")

    check_states(["stopped"] * 3, 0)
    expect("状态未知" not in cli("list"), "stopped displayed as unknown")
    allow = ["--allow-email", "alice@example.test"]
    cli("route", "access", "swagger", *allow, ok=False)
    cli("route", "stop", "doc", "--all", ok=False)
    expect(not fake.apps and not fake.writes, "invalid migration touched remote resources")
    fake.reject_ingress = True
    cli("route", "stop", "--all", ok=False)
    expect(not fake.writes, "simulated remote rejection was ignored")
    check_states(["disabled"] * 3, 0)
    cli("route", "stop", "--all")
    expect(len(fake.writes) == 1, "expected a single 404 snapshot on retry")
    check_ingress(0)

    for i, r in enumerate(routes[:2]):
        cli("route", "access", r["name"], *allow)
        check_states(["disabled"] * 3, i + 1)
        check_ingress(0)
    for i, r in enumerate(routes[:2]):
        cli("up", r["name"])
        check_ingress(i + 1)
    before = len(fake.writes)
    cli("up", "idea-mcp1", ok=False)
    expect(len(fake.writes) == before and len(fake.apps) == 2, "unprotected route was published")
    check_states(["stopped", "stopped", "disabled"], 2)
    check_ingress(2)


if __name__ == "__main__":
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), fake.FakeCloudflare) as api:
        thread = threading.Thread(target=api.serve_forever, daemon=True)
        thread.start()
        try:
            with tempfile.TemporaryDirectory(prefix="cft-legacy-") as home:
                exercise(Path(home), api.server_port)
        finally:
            api.shutdown()
            thread.join(timeout=3)
    print("Legacy CLI smoke passed: list/status, batch 404 retry, Access, DNS and route isolation.")
