# cftunnel Cloudflare Access-only

Read [the setup and security guide](../docs/cloudflare-access.md) before publishing a route.

- Build from this checkout. Do not install the original upstream prebuilt version over this variant.
- Never ask someone to paste their Cloudflare management token in chat, logs, or an argument. Use the masked `cftunnel init` prompt or a private token file.
- Cloud routes require a dedicated hostname and an explicit Access email allowlist. Verify the user authorized the exact hostname, local port and permission list before running a publishing command. Do not substitute a public route, Quick Tunnel or Relay to get around a failure.
- Use `cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com` only with the user's actual values. The source service must listen on loopback.
- `cftunnel down wiki` and `cftunnel up wiki` operate on one route. Without the name these commands affect the whole tunnel.
- Local status is not evidence that Cloudflare enforced a policy. Confirm access with an authorized and an unauthorized client before treating the route as ready.
