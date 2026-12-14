# cftunnel · Cloudflare Access-only

[English](README.en.md)

Cloud 模式只发布受 **Cloudflare Access** 保护的命名 HTTP / HTTPS / WebSocket 路由。Cloudflare 负责登录和授权；`cloudflared` 在转发前验证 Cloudflare 签发的令牌。cftunnel 不接受用户密码或 Bearer 凭证，不运行本机鉴权代理。

## 快速开始

需要 Cloudflare 账户、自有域名、已启用的 Zero Trust 组织和带相关权限的 API Token。之后创建 Access 应用、设置邮箱白名单、配置隧道和启停路由都用 cftunnel，不需要打开 Access 后台。详见[配置和安全说明](docs/cloudflare-access.md)。

用 Go 1.25.7 或更新版本从本源码构建：

```sh
go build -trimpath -o cftunnel .
```

Windows PowerShell：`go build -trimpath -o cftunnel.exe .`。此构建不从原上游安装器或自更新渠道下载二进制。

```sh
cftunnel init --account <账户ID>
cftunnel create my-tunnel
cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com
cftunnel up
```

`init` 提示隐藏输入 API Token。需要自动化时，可以让进程读取受权限保护的 `--token-file`，或使用 `CFTUNNEL_API_TOKEN` 与 `CFTUNNEL_ACCOUNT_ID` 环境变量。不要把真实凭证放进命令行、文档或聊天。

| 命令 | 用途 |
| --- | --- |
| `cftunnel wizard -h` | 查看向导所需的域名、端口和许可邮箱 |
| `cftunnel route access wiki -h` | 为已配置的路由创建或核对 Access 应用 |
| `cftunnel down wiki` / `cftunnel up wiki` | 只停用 / 启用 wiki，不移除 DNS 或重启其他路由 |
| `cftunnel route stop wiki` / `cftunnel route start wiki` | 同上 |
| `cftunnel list` / `cftunnel status --json` | 查看本机配置，不是 Access 登录测试 |
| `cftunnel down` / `cftunnel up` | 停止 / 启动整个隧道 |
| `cftunnel remove wiki` | 删除 cftunnel 路由及其 DNS 设置，保留 Access 应用 |

不兼容旧的 Cloud 密码、Bearer、公开路由和 `trycloudflare.com` Quick Tunnel。不要把旧版本当作回退渠道重新启动公开路由。Relay 是独立模式，不使用 Cloudflare Access；不要用 Relay 为同一个受保护服务开放另一个入口。

独立的 Relay 模式可用 `cftunnel relay -h` 查看命令；原项目的[中继服务端部署说明](https://github.com/qingchencloud/cftunnel/blob/9654f3c0820aef04bd07a9deb9592d9567bfd5c2/README.md#relay-server)仅供 Relay 参考，旧 Cloud 示例不适用。

许可证：[MIT](LICENSE)。
