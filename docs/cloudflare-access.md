# Cloudflare Access-only 使用说明

## 1. 一次性准备

- Cloudflare 账户、账户 ID、已启用的 Zero Trust 组织，以及账户中的有效域名。
- 给该账户及目标域名签发最小权限 API Token：账户 `Cloudflare Tunnel: Edit`、`Access: Apps and Policies Write`、`Access: Organizations, Identity Providers, and Groups Read`，域名 `DNS: Edit`、`Zone: Read`。参见[官方权限列表](https://developers.cloudflare.com/fundamentals/api/reference/permissions/)。
- 用 Zero Trust 组织中**已有的登录方式**。邮箱许可名单只定义谁能被授权，不自动启用邮箱验证码、SSO 或更改组织的登录设置。如果你配置的是仅允许账户成员的 Cloudflare 登录，非成员还需要你提前接好适用的身份提供商。

完成上述账户准备后，不需要进 Cloudflare Access 网页创建应用、配置白名单或绑定路由。本版本不会替你创建 Cloudflare 账号、签发第一个管理令牌或更改账户级设置。使用现有的命名隧道需要相应的管理授权。

## 2. 发布服务

先把源服务绑定到 **127.0.0.1:8080**，不要监听 `0.0.0.0`，也不要发布容器端口到所有网卡。若在 Docker 中运行源服务，例如映射 `127.0.0.1:8080:8080`，确保 cloudflared 所在环境实际能访问这个回环入口。

```sh
cftunnel init --account <ACCOUNT_ID>
cftunnel create my-tunnel
cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com --allow-email bob@example.com
cftunnel up
```

把示例地址换成实际允许登录的邮箱和自有域名。每条 Cloud 路由只对应一个完整域名和一套 Access 配置，不支持通配符或只保护部分路径。邮箱名单至少一项；不配置就不发布。cftunnel 创建并核对 Access 应用/策略，再同步带 JWT 检查的 ingress，确认回读正确才创建 DNS；遇到已有不匹配的 Access 应用或任何已有 DNS 记录，拒绝覆盖。重新启用路由时会回读 Access 应用、AUD 和邮箱策略，未确认则不启用；停用不依赖 Access 应用读取成功。失败后可能留下一条 Access 应用或未发布的 ingress 配置，请核对报错后重试；CLI 不会为绕过失败而发布无鉴权路由。

可用 `cftunnel wizard -h` 看新建向导。也可以对已有本机路由执行：

```sh
cftunnel route access wiki --allow-email alice@example.com --allow-email bob@example.com
```

此命令只有在现有应用配置与所要求的保护相符时才复用它，不会自动覆写冲突策略。旧密码/旧 Bearer 不会生效；不要把旧凭证当成 Access 登录凭证。若有无人值守的 API 客户端，需另行配置 [Cloudflare Service Auth 和 Service Token](https://developers.cloudflare.com/cloudflare-one/access-controls/service-credentials/service-tokens/) 并逐一验证；本 CLI 的邮箱名单流程不创建这类机器策略。

## 3. 单路由启停

```sh
cftunnel down wiki
cftunnel up wiki
cftunnel list
cftunnel status --json
```

`down wiki` 把这一条域名的 ingress 改为 404，不改变其他路由的预期状态，不移除 DNS、Access 应用或重启整个隧道。Access 边缘仍可能先显示登录界面。传播后对新请求生效；已经建立的 WebSocket 不保证立即断开。若报“未确认”，代表远端可能尚未执行，不能把本机状态当作确认。重试同一条命令，并从可信客户端核对。

不带名称的 `up` / `down` 管理整个隧道。要彻底移除该域名的 cftunnel 路由和 DNS，用 `cftunnel remove wiki`；保留 Access 应用及策略，不会误删账户里的授权对象。

## 4. 本机防护和验证

- cftunnel 不运行用户鉴权代理。Cloudflare Access 负责身份验证和策略；cloudflared 只在回环转发前校验云端签发的 JWT 及其应用 AUD。见 [Protect with Access](https://developers.cloudflare.com/tunnel/reference/origin-parameters/#access)。
- 源服务监听回环地址是部署者必须完成的操作。cftunnel 核对目标地址，不会自动改动应用监听、防火墙、反向代理、Docker 或其他隧道；不要保留公网直连、旁路域名或 LAN 端口。
- API 和隧道凭证与访问者凭证不同，在本机按需使用。不要把配置文件、令牌文件、日志或 `portable` 目录放在共享位置；Unix 下配置文件应为 `0600`，Windows 下 CLI 会检查配置目录和凭证文件的 ACL，只接受当前用户、SYSTEM 和本机管理员。不要放到共享目录。
- 自动安装 cloudflared 只接受 [Cloudflare 官方发布](https://developers.cloudflare.com/tunnel/downloads/)的资产及其 SHA-256，不走第三方镜像。对先前安装的可执行文件，请自行确认它来自可信来源。
- 请用普通用户运行 `cftunnel up`，本版本不注册特权系统服务；若已配置旧 Cloud 系统服务，先明确卸载后再切换。Windows 不从 PATH 运行 cloudflared，只用通过权限检查的本机私有目录内的版本。
- `destroy` 和 `reset` 不会在远端清理失败时丢掉 Cloud 配置；确认成功后，`reset` 只清理 Cloud 设置，保留 Relay 设置和本地文件。
- 上线确认：无登录会话不能进入应用；允许邮箱登录后可访问；未允许的账户不能访问；停用目标路由后验证该路由的新请求不可达且另一条路由正常。控制平面模拟测试不等于真实身份登录验证。

模拟联调需用 `go build -tags cftunnel_test_api` 构建专用测试程序；该程序只连接本机模拟端点，不可用于发布。正常构建固定使用 Cloudflare 官方 API。
