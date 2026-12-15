# cftunnel · Cloudflare Access-only

[简体中文](README.md)

Cloud mode publishes named HTTP/HTTPS/WebSocket routes only behind Cloudflare Access. Cloudflare handles sign-in and authorization. Before forwarding, `cloudflared` verifies the Cloudflare-issued token. cftunnel does not run a local sign-in proxy or accept route passwords and Bearer tokens.

## Quick start

You need a Cloudflare account, an active domain, an enabled Zero Trust organization, and a scoped API token. After that, the named route and its Access application and policy can be configured from cftunnel alone. See the [setup and security guide](docs/cloudflare-access.md).

Build from this source with Go 1.25.7 or later:

```sh
go build -trimpath -o cftunnel .
```

For Windows, build with `go build -trimpath -o cftunnel.exe .`. Do not use the original upstream installer or updater for this variant.

```sh
cftunnel init --account <account-id>
cftunnel create my-tunnel
cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com
cftunnel up -d
cftunnel list
```

`init` supports a masked token prompt and `--token-file` for unattended use. You can also use `CFTUNNEL_API_TOKEN` and `CFTUNNEL_ACCOUNT_ID` in the environment. Do not share actual tokens in chat or on a command line.

### Forward to a hostname or IP

`--domain` names the public Access application. `--origin` tells the connector where to send requests. For example, to add a route to another host:

```sh
cftunnel add api --origin https://backend.example.net:9443 --domain api.example.com --allow-email alice@example.com
```

Other valid examples include `http://192.168.1.20:8080` and `https://[2001:db8::20]:8443`. The positional port remains a shortcut for `http://127.0.0.1:PORT`; do not combine it with `--origin`. Supply only a trusted origin you are authorized to use. **Access protects the published hostname, not direct connections to the origin.** Prefer HTTPS between hosts and restrict direct access at the origin to the connector or your private network.

### Start, inspect and stop

| Command | Purpose |
| --- | --- |
| `cftunnel wizard -h` | Use either `--port` or `--origin` with the wizard |
| `cftunnel route access -h` | Show the Access email allowlist options for an existing route |
| `cftunnel down wiki` / `cftunnel up wiki` | Disable or enable wiki without dropping other routes or editing DNS |
| `cftunnel route stop wiki` / `cftunnel route start wiki` | Same route-local operations |
| `cftunnel route stop --all` | Disable **all** Cloud routes without deleting DNS or Access or stopping the connector. Only for a dedicated tunnel during an approved outage |
| `cftunnel up` | Stream logs in the foreground by default. Press Ctrl+C to stop |
| `cftunnel up -d` / `cftunnel up --detach` | Start in the background. Follow logs with `cftunnel logs -f` |
| `cftunnel list` / `cftunnel list --json` | Inspect the local connector PID, route configuration and runtime status |
| `cftunnel down` | Stop the whole tunnel |
| `cftunnel remove wiki` | Remove the cftunnel route and DNS entry, keeping the Access application |

With foreground mode, use another terminal for `list` or `down`. An enabled route can be stopped. A running route means its local connector process is alive and the route is enabled, not that the origin or public URL is reachable. `up wiki` does not start the connector and cannot be combined with `-d`.

**Upgrading older routes:** With the connector stopped, an enabled route without Access remains `unconfigured` but reports `stopped`. To migrate several such routes, read the [outage and migration notes](docs/cloudflare-access.md#legacy-routes) first. Disable all routes with `cftunnel route stop --all`, then bind each interactive route using `cftunnel route access wiki --allow-email alice@example.com` and re-enable it with `cftunnel up wiki` (substitute your own name and email). Check each result before proceeding. Do not enable automation clients that cannot complete interactive sign-in. Run `cftunnel up` only if the connector is stopped. The table uses terminal display widths; use a wider window or `list --json` if rows wrap.

Legacy Cloud passwords, Bearer credentials, unauthenticated routes, and public Quick Tunnels are not supported. Relay is separate and is not protected by Cloudflare Access. Do not point it at an origin that must be reachable only through Access.

Run `cftunnel relay -h` for the separate Relay mode. The original [Relay server guide](https://github.com/qingchencloud/cftunnel/blob/9654f3c0820aef04bd07a9deb9592d9567bfd5c2/README.en.md#relay-server) applies only to Relay, not this build’s Cloud mode.

License: [MIT](LICENSE).
