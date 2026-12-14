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
cftunnel up
```

`init` supports a masked token prompt and `--token-file` for unattended use. You can also use `CFTUNNEL_API_TOKEN` and `CFTUNNEL_ACCOUNT_ID` in the environment. Do not share actual tokens in chat or on a command line.

| Command | Purpose |
| --- | --- |
| `cftunnel wizard -h` | See the domain, port, and permitted email options |
| `cftunnel route access wiki -h` | Create or verify Access for an existing route |
| `cftunnel down wiki` / `cftunnel up wiki` | Disable or enable wiki without dropping other routes or editing DNS |
| `cftunnel route stop wiki` / `cftunnel route start wiki` | Same route-local operations |
| `cftunnel list` / `cftunnel status --json` | Inspect local configuration, not a live login test |
| `cftunnel down` / `cftunnel up` | Stop or start the whole tunnel |
| `cftunnel remove wiki` | Remove the cftunnel route and DNS entry, keeping the Access application |

Legacy Cloud passwords, Bearer credentials, unauthenticated routes, and public Quick Tunnels are not supported. Relay is separate and is not protected by Cloudflare Access. Do not point it at an origin that must be reachable only through Access.

Run `cftunnel relay -h` for the separate Relay mode. The original [Relay server guide](https://github.com/qingchencloud/cftunnel/blob/9654f3c0820aef04bd07a9deb9592d9567bfd5c2/README.en.md#relay-server) applies only to Relay, not this build’s Cloud mode.

License: [MIT](LICENSE).
