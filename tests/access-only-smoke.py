"""Linux CLI/control-plane smoke test, localhost API and synthetic credentials only.

Use a fresh temporary build: go build -tags cftunnel_test_api -o <temporary-cli> .
Run CFT_BINARY=<temporary-cli> python3 tests/access-only-smoke.py.
Never distribute the test build.
"""
import fcntl
import hashlib
import http.server
import json
import os
import pathlib
import shutil
import subprocess
import tempfile
import threading
import urllib.parse

BINARY = pathlib.Path(os.environ["CFT_BINARY"]).resolve()
ACCOUNT = "a" * 32
ZONE = "b" * 32
TUNNEL = "deadbeef-0000-4000-8000-000000000001"
TOKEN = "cftunnel-test-fixture"
writes = []
apps = {}
dns = {}
drop_access = False
reject_ingress = False
poison_app = False

class FakeCloudflare(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def respond(self, result, status=200):
        body = json.dumps({"success": status < 400, "errors": [],
                           "messages": [], "result": result}).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def incoming(self):
        return json.loads(self.rfile.read(int(self.headers["Content-Length"])))

    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        path = url.path.removeprefix("/client/v4")
        page = int(urllib.parse.parse_qs(url.query).get("page", ["1"])[0])
        if path == "/zones":
            self.respond([{"id": ZONE, "name": "example.test", "status": "active",
                           "account": {"id": ACCOUNT}, "paused": False}] if page == 1 else [])
        elif path == "/user/tokens/verify" or path.endswith("/tokens/verify"):
            self.respond({"id": "a" * 32, "status": "active"})
        elif path.endswith("/access/organizations"):
            self.respond({"auth_domain": "fixture.cloudflareaccess.com"})
        elif path.endswith("/access/identity_providers"):
            self.respond([{"id": "d" * 32, "name": "Cloudflare", "type": "Cloudflare"}])
        elif path.endswith("/access/apps"):
            self.respond(list(apps.values()) if page == 1 else [])
        elif "/access/apps/" in path:
            app_id, _, suffix = path.split("/access/apps/", 1)[1].partition("/")
            app = apps.get(app_id)
            if app and suffix == "policies":
                self.respond(app["policies"])
            else:
                self.respond(app, 200 if app else 404)
        elif "/dns_records/" in path:
            record_id = path.rsplit("/", 1)[-1]
            record = next((v for v in dns.values() if v["id"] == record_id), None)
            self.respond(record, 200 if record else 404)
        elif path.endswith("/dns_records"):
            names = urllib.parse.parse_qs(url.query).get("name.exact", [])
            self.respond([v for k, v in dns.items() if not names or k in names])
        elif path.endswith("/token"):
            self.respond("fixture-tunnel-token")
        elif path.endswith("/configurations"):
            self.respond({"config": {"ingress": writes[-1]}} if writes else {})
        else:
            self.respond({"unexpected": self.path}, 404)

    def do_POST(self):
        global poison_app
        path = urllib.parse.urlsplit(self.path).path
        payload = self.incoming()
        if path.endswith("/cfd_tunnel"):
            self.respond({"id": TUNNEL, "name": payload["name"]})
        elif path.endswith("/access/apps"):
            host = payload["destinations"][0]["uri"]
            assert payload["type"] == "self_hosted"
            assert len(payload["policies"]) == 1
            app_hash = hashlib.sha256(host.encode()).hexdigest()
            app_id, aud = app_hash[:32], app_hash
            app = {**payload, "id": app_id, "aud": aud}
            if poison_app:
                poison_app = False
                app["policies"][0]["include"] = [{"everyone": {}}]
            apps[app_id] = app
            self.respond(app)
        elif path.endswith("/dns_records"):
            host = payload["name"]
            app = next(a for a in apps.values() if a["destinations"][0]["uri"] == host)
            rule = next(r for r in writes[-1] if r.get("hostname") == host)
            assert rule["originRequest"]["access"] == {"required": True, "teamName": "fixture", "audTag": [app["aud"]]}
            assert payload["proxied"] and payload["content"] == f"{TUNNEL}.cfargotunnel.com"
            record = {"id": hashlib.sha256(host.encode()).hexdigest()[:32], **payload}
            dns[host] = record
            self.respond(record)
        else:
            self.respond({"unexpected": self.path}, 404)

    def do_DELETE(self):
        path = urllib.parse.urlsplit(self.path).path
        if "/dns_records/" in path:
            record_id = path.rsplit("/", 1)[-1]
            host = next((k for k, v in dns.items() if v["id"] == record_id), None)
            if host:
                del dns[host]
                self.respond({"id": record_id})
                return
        self.respond({"unexpected": self.path}, 404)

    def do_PUT(self):
        global drop_access, reject_ingress
        path = urllib.parse.urlsplit(self.path).path
        payload = self.incoming()
        assert path.endswith("/configurations"), path
        values = payload["config"]["ingress"]
        if reject_ingress:
            reject_ingress = False
            self.respond({}, 400)
            return
        if drop_access:
            drop_access = False
            values = [{k: v for k, v in r.items() if k != "originRequest"} for r in values]
        writes.append(values)
        self.respond({"config": {"ingress": values}})

def expect(result, detail):
    if not result:
        raise AssertionError(detail)

def selected(host):
    return next(r for r in writes[-1] if r.get("hostname") == host)

if __name__ == "__main__":
    api = http.server.ThreadingHTTPServer(("127.0.0.1", 0), FakeCloudflare)
    threading.Thread(target=api.serve_forever, daemon=True).start()
    try:
        with tempfile.TemporaryDirectory(prefix="access-only-") as home:
            binary = shutil.copy2(BINARY, pathlib.Path(home, "cftunnel"))
            env = {"PATH": os.defpath}
            env.update(HOME=home, NO_PROXY="127.0.0.1,localhost",
                       CLOUDFLARE_BASE_URL=f"http://127.0.0.1:{api.server_port}/")
            cred = pathlib.Path(home, "fixture-token")
            cred.write_text(TOKEN, encoding="utf-8")
            cred.chmod(0o600)

            def cli(*args, ok=True):
                p = subprocess.run([binary, *args], cwd=home, env=env,
                                   capture_output=True, text=True, timeout=25, stdin=subprocess.DEVNULL)
                expect((p.returncode == 0) == ok, (args, p.returncode, p.stderr, p.stdout))
                return p.stdout

            cli("offline-test-build")
            cli("init", "--account", ACCOUNT, "--token-file", str(cred))
            config = pathlib.Path(home, ".cftunnel", "config.yml")
            expect((config.stat().st_mode & 0o777) == 0o600, "private config mode")
            cli("create", "test-tunnel")
            # Relay and Cloud write the same file: both must respect the edit lock.
            saved = config.read_bytes()
            with (config.parent / "cloud-routes.lock").open("r+") as lock:
                fcntl.flock(lock.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
                cli("relay", "init", "--server", "127.0.0.1:7000", "--token", "synthetic-only", ok=False)
                expect(config.read_bytes() == saved, "Relay ignored the shared Cloud config lock")
            cli("relay", "init", "--server", "127.0.0.1:7000", "--token", "synthetic-only")
            cli("quick", "8080", ok=False)
            cli("add", "wiki", "8080", "--domain", "wiki.example.test", ok=False)
            cli("add", "wiki", "8080", "--domain", "wiki.example.test", "--bearer", "fixture", ok=False)
            expect(not apps and not dns and not writes, "rejected input mutated the remote configuration")

            alice = ["--allow-email", "alice@example.test"]
            bob = ["--allow-email", "bob@example.test"]
            # An existing DNS name is never adopted or replaced, even before an Access app exists.
            dns["taken.example.test"] = {"name": "taken.example.test", "id": "c" * 32,
                                         "type": "CNAME", "content": "unrelated.example.test", "proxied": True}
            cli("add", "taken", "8082", "--domain", "taken.example.test", *alice, ok=False)
            expect(not apps and not writes and len(dns) == 1, "existing DNS name was not preserved")
            del dns["taken.example.test"]
            cli("add", "wiki", "8080", "--domain", "wiki.example.test", *alice)
            cli("add", "api", "8081", "--domain", "api.example.test", *bob)
            expect({"wiki.example.test", "api.example.test"} <= dns.keys(), dns)
            wiki = selected("wiki.example.test")
            other = selected("api.example.test")
            expect(wiki["service"] == "http://127.0.0.1:8080", wiki)
            expect(wiki["originRequest"]["access"]["audTag"] != other["originRequest"]["access"]["audTag"],
                   "distinct applications must have distinct audiences")

            dns_before = dict(dns)
            reject_ingress = True
            cli("down", "wiki", ok=False)
            expect(selected("wiki.example.test") == wiki, "the mock rejected the stop")
            desired = json.loads(cli("status", "--json").strip())
            wiki_status = next(r for r in desired["cloud"]["routes"] if r["name"] == "wiki")
            expect(wiki_status.get("enabled") is False, wiki_status)
            cli("down", "wiki")
            expect(selected("wiki.example.test")["service"] == "http_status:404", writes[-1])
            expect(selected("api.example.test") == other and dns == dns_before, writes[-1])
            # A changed allowlist must not be silently adopted by route start.
            wiki_app = next(a for a in apps.values() if a["domain"] == "wiki.example.test")
            selector = wiki_app["policies"][0]["include"][0]["email"]
            selector["email"] = "bob@example.test"
            before = len(writes)
            cli("up", "wiki", ok=False)
            expect(len(writes) == before and selected("wiki.example.test")["service"] == "http_status:404",
                   "a changed cloud policy re-enabled a stopped route")
            expect(selector["email"] == "bob@example.test" and len(apps) == 2,
                   "read-only verification replaced the remote policy")
            selector["email"] = "alice@example.test"
            cli("up", "wiki")
            expect(selected("wiki.example.test") == wiki, writes[-1])
            expect(selected("api.example.test") == other and dns == dns_before, writes[-1])

            status = json.loads(cli("status", "--json"))
            expect({r["name"] for r in status["cloud"]["routes"]} >= {"wiki", "api"}, status)
            cli("route", "access", "wiki", *bob, ok=False)
            expect(selected("wiki.example.test") == wiki and dns == dns_before, dns)

            poison_app = True
            cli("add", "bad-app", "9000", "--domain", "bad-app.example.test", *alice, ok=False)
            expect(dns == dns_before, "an unverified Access policy published DNS")
            drop_access = True
            cli("add", "bad-tunnel", "9001", "--domain", "bad-tunnel.example.test", *alice, ok=False)
            expect(dns == dns_before, "an unverified ingress published DNS")
            expect(selected("wiki.example.test") == wiki and selected("api.example.test") == other,
                   "unconfirmed add did not restore the existing protected routes")
            expect(not any(r.get("hostname") == "bad-tunnel.example.test" for r in writes[-1]),
                   "unconfirmed add did not withdraw the new ingress")
            # If DNS has been reassigned outside cftunnel, keep the record and our stopped route.
            previous_target = dns["wiki.example.test"]["content"]
            dns["wiki.example.test"]["content"] = "unrelated.example.test"
            cli("remove", "wiki", ok=False)
            expect(selected("wiki.example.test")["service"] == "http_status:404" and
                   dns["wiki.example.test"]["content"] == "unrelated.example.test",
                   "remove deleted a DNS record pointing to another target")
            dns["wiki.example.test"]["content"] = previous_target
            cli("remove", "wiki")
            expect("wiki.example.test" not in dns and "api.example.test" in dns and
                   selected("api.example.test") == other and wiki_app["id"] in apps,
                   "removing the route changed its Access app or an unrelated route")
    finally:
        api.shutdown()
        api.server_close()
    print("Access-only CLI smoke passed: initialization, real CLI commands, Access app/readback, protected DNS ordering, rejecting drift, isolated route toggles and owned DNS cleanup.")
