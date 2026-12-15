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
cftunnel up -d
cftunnel list
```

`init` 提示隐藏输入 API Token。需要自动化时，可以让进程读取受权限保护的 `--token-file`，或使用 `CFTUNNEL_API_TOKEN` 与 `CFTUNNEL_ACCOUNT_ID` 环境变量。不要把真实凭证放进命令行、文档或聊天。

### 把请求转发到指定域名或 IP

`--domain` 是访客访问的域名，`--origin` 是连接器实际访问的 HTTP(S) 地址。例如，新增一条转发到其他主机的路由：

```sh
cftunnel add api --origin https://backend.example.net:9443 --domain api.example.com --allow-email alice@example.com
```

也可指定 `http://192.168.1.20:8080` 或 `https://[2001:db8::20]:8443`。原来的端口写法等价于 `http://127.0.0.1:端口`，不能与 `--origin` 同用。只转发到授权使用的可信源站。**Access 只保护发布的域名，不保护直连源站的请求。** 跨主机优先用 HTTPS，并在源站限制允许直连的网络或连接器地址。

### 启动、查看与停止

| 命令 | 用途 |
| --- | --- |
| `cftunnel wizard -h` | 查看向导参数，`--port` 与 `--origin` 二选一 |
| `cftunnel route access -h` | 查看已有路由的 Access 邮箱白名单用法 |
| `cftunnel down wiki` / `cftunnel up wiki` | 只停用 / 启用 wiki，不移除 DNS 或重启其他路由 |
| `cftunnel route stop wiki` / `cftunnel route start wiki` | 同上 |
| `cftunnel route stop --all` | 停用此隧道**所有** Cloud 路由，保留 DNS 和 Access，不停止连接器。仅用于允许全部中断的专用隧道 |
| `cftunnel up` | 默认在前台显示日志，按 Ctrl+C 停止 |
| `cftunnel up -d` / `cftunnel up --detach` | 后台运行，使用 `cftunnel logs -f` 查看日志 |
| `cftunnel list` / `cftunnel list --json` | 查看连接器、PID 及每条路由的启用设置和本机运行状态 |
| `cftunnel down` | 停止整个隧道 |
| `cftunnel remove wiki` | 删除 cftunnel 路由及其 DNS 设置，保留 Access 应用 |

前台运行时，可从另一个终端执行 `list` 或 `down`。已启用不代表正在运行；“运行中”只表示匹配的本机连接器进程存活且路由已启用，不保证源站或外部访问正常。`up wiki` 不会启动整个隧道，也不能与 `-d` 同用。

**旧路由升级：** 若 `list` 能读出多条已启用但 `unconfigured` 的路由，未启动连接器时会分别显示“已启用 / 未运行”。新版本不会自动公开这些路由或添加鉴权。请先阅读[多条旧路由的迁移步骤](docs/cloudflare-access.md#legacy-routes)，无需手改配置。表格按终端显示宽度对齐；窗口较窄时请拉宽窗口或使用 `list --json`。

不兼容旧的 Cloud 密码、Bearer、公开路由和 `trycloudflare.com` Quick Tunnel。不要把旧版本当作回退渠道重新启动公开路由。Relay 是独立模式，不使用 Cloudflare Access；不要用 Relay 为同一个受保护服务开放另一个入口。

独立的 Relay 模式可用 `cftunnel relay -h` 查看命令；原项目的[中继服务端部署说明](https://github.com/qingchencloud/cftunnel/blob/9654f3c0820aef04bd07a9deb9592d9567bfd5c2/README.md#relay-server)仅供 Relay 参考，旧 Cloud 示例不适用。

许可证：[MIT](LICENSE)。
