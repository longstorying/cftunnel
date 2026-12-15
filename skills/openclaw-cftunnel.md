# cftunnel Cloudflare Access-only

Read [the setup and security guide](../docs/cloudflare-access.md) before publishing a route.

- Build from this checkout. Do not install the original upstream prebuilt version over this variant.
- Never ask someone to paste their Cloudflare management token in chat, logs, or an argument. Use the masked `cftunnel init` prompt or a private token file.
- Cloud routes require a dedicated hostname and an explicit Access email allowlist. Verify the user authorized the exact public hostname, trusted origin URL or local port, and permission list before running a publishing command. Do not substitute a public route, Quick Tunnel or Relay to get around a failure.
- Use `cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com` only with the user's actual values. For other hosts replace the positional port with `--origin https://backend.example.net:9443`. Prefer HTTPS and restrict direct access to the origin; Access protects only the published hostname.
- `cftunnel down wiki` and `cftunnel up wiki` operate on one route. Without the name these commands affect the whole tunnel. `cftunnel up` runs in the foreground. Use `cftunnel up -d` to detach; never combine `-d` with a route name.
- `cftunnel list --json` distinguishes enabled routes from a running local connector. Local status is not evidence that Cloudflare enforced a policy. Confirm access with an authorized and an unauthorized client before treating the route as ready.
