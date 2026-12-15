# Cloudflare Access-only 使用说明

## 1. 一次性准备

- Cloudflare 账户、账户 ID、已启用的 Zero Trust 组织，以及账户中的有效域名。
- 给该账户及目标域名签发最小权限 API Token：账户 `Cloudflare Tunnel: Edit`、`Access: Apps and Policies Write`、`Access: Organizations, Identity Providers, and Groups Read`，域名 `DNS: Edit`、`Zone: Read`。参见[官方权限列表](https://developers.cloudflare.com/fundamentals/api/reference/permissions/)。
- 用 Zero Trust 组织中**已有的登录方式**。邮箱许可名单只定义谁能被授权，不自动启用邮箱验证码、SSO 或更改组织的登录设置。如果你配置的是仅允许账户成员的 Cloudflare 登录，非成员还需要你提前接好适用的身份提供商。

完成上述账户准备后，不需要进 Cloudflare Access 网页创建应用、配置白名单或绑定路由。本版本不会替你创建 Cloudflare 账号、签发第一个管理令牌或更改账户级设置。使用现有的命名隧道需要相应的管理授权。

## 2. 发布服务

如果应用和连接器在同一台主机，建议让应用只监听 **127.0.0.1:8080**。Docker 可映射 `127.0.0.1:8080:8080`，前提是 cloudflared 能从它所在的环境访问该端口。跨主机转发请看下方 `--origin` 示例。

```sh
cftunnel init --account <ACCOUNT_ID>
cftunnel create my-tunnel
cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com --allow-email bob@example.com
cftunnel up -d
```

把示例地址换成实际允许登录的邮箱和自有域名。每条 Cloud 路由只对应一个完整域名和一套 Access 配置，不支持通配符或只保护部分路径。邮箱名单至少一项；不配置就不发布。cftunnel 创建并核对 Access 应用/策略，再同步带 JWT 检查的 ingress，确认回读正确才创建 DNS；遇到已有不匹配的 Access 应用或任何已有 DNS 记录，拒绝覆盖。重新启用路由时会回读 Access 应用、AUD 和邮箱策略，未确认则不启用；停用不依赖 Access 应用读取成功。失败后可能留下一条 Access 应用或未发布的 ingress 配置，请核对报错后重试；CLI 不会为绕过失败而发布无鉴权路由。

### 使用其他主机作为源站

`--domain` 是访客使用的精确域名，`--origin` 是 **cloudflared 所在网络**可达的目标，不需要将目标暴露到公网。以下为三个独立示例，实际使用时替换域名、地址和邮箱：

```sh
cftunnel add api --origin https://backend.example.net:9443 --domain api.example.com --allow-email alice@example.com
cftunnel add intranet --origin http://192.168.1.20:8080 --domain intranet.example.com --allow-email alice@example.com
cftunnel add reports --origin 'https://[2001:db8::20]:8443' --domain reports.example.com --allow-email alice@example.com
```

- 原来的 `add wiki 8080` 是 `--origin http://127.0.0.1:8080` 的简写，二选一。`wizard` 同理，在 `--port` 和 `--origin` 中选一个。向导在已保存路由、尚无连接器运行时仍自动在后台启动。
- 使用 `http://` 或 `https://`、主机名或单播 IP、可选端口（1–65535）。IPv6 使用方括号；国际化域名用 Punycode。省略端口时使用协议默认值。不要带账号、密码、子路径、查询参数或片段。
- 不要将源站设为同一公开入口或经 DNS 别名指回该入口。CLI 拒绝相同的主机名，不主动解析其他别名或探测目标。不要发布管理接口、云实例元数据等敏感端点。
- 非回环源站的 HTTP Host 设为目标主机及显式端口。优先用 HTTPS，证书必须与目标域名或 IP 匹配。本版本不跳过证书校验。HTTP 源站的最后一段网络连接没有加密，公网入口使用 HTTPS 也不能改变这一点。

可用 `cftunnel wizard -h` 看新建向导。也可以对已有本机路由执行：

```sh
cftunnel route access wiki --allow-email alice@example.com --allow-email bob@example.com
```

此命令只有在现有应用配置与所要求的保护相符时才复用它，不会自动覆写冲突策略。旧密码/旧 Bearer 不会生效；不要把旧凭证当成 Access 登录凭证。这里管理的 Access 应用只接受约定的邮箱名单策略，不支持追加其他策略（包括 Service Auth）或将旧 Bearer 作为机器凭据；策略不符时重新核验会失败。

<a id="legacy-routes"></a>
### 多条旧路由一起迁移（0.9.1 起）

适用于 `cftunnel list` 能读出多条已启用但鉴权为 `unconfigured` 的路由。此时直接逐条配置会被其他未受保护的路由阻止；升级程序不会自动改动访问策略。若配置文件包含不兼容的旧字段或权限检查失败，先解决读取问题，不要用 `reset`、`destroy` 清空配置。

1. 确认这是 **cftunnel 独占管理、允许所有入口中断** 的隧道。核对本机路由清单完整，私下备份配置，检查上文的令牌权限和登录方式。每次同步都会替换整个隧道的入口规则；不要在其他工具或机器也管理该入口时执行。
2. 执行 `cftunnel route stop --all`。这会保留 DNS、Access 应用和连接器进程，把当前配置的所有 Cloud 路由置为停用并同步 404。不改变独立的 Relay。若远端未确认，本地也会继续显示已停用，**不能假定已阻断流量**；先重试同一命令，确认成功再继续。
3. 下面假设有两条面向浏览器的路由 wiki 和 docs。按实际路由名和完整的邮箱白名单替换示例，逐条执行，任何一步失败都先停止。设置 Access 不会顺带启用路由；确认每条配置成功后再启用。

```sh
cftunnel route access wiki --allow-email alice@example.com
cftunnel route access docs --allow-email alice@example.com
cftunnel up wiki
cftunnel up docs
cftunnel list
```

4. 只有连接器未运行时才执行 `cftunnel up` 或 `cftunnel up -d`。用隐私窗口验证访问控制（见第 4 节）。不支持交互式邮箱登录的自动化客户端请保持停用，不要用旧 Bearer 或替代入口绕开 Access。

## 3. 运行、停止和查看状态

```sh
cftunnel down wiki
cftunnel up wiki
cftunnel list
cftunnel list --json
```

`down wiki` 把这一条域名的 ingress 改为 404，不改变其他路由的预期状态，不移除 DNS、Access 应用或重启整个隧道。Access 边缘仍可能先显示登录界面。传播后对新请求生效；已经建立的 WebSocket 不保证立即断开。若报“未确认”，代表远端可能尚未执行，不能把本机状态当作确认。重试同一条命令，并从可信客户端核对。

- **整个隧道**：`cftunnel up` 默认占用前台并输出日志，Ctrl+C 可停止；另一个终端也可执行 `cftunnel down`。需要后台运行时改用 `cftunnel up -d` 或 `cftunnel up --detach`，日志用 `cftunnel logs -f` 查看。原先依赖 `up` 自动返回的脚本需加 `-d`。
- **单条路由**：`up wiki` 只启用路由，不负责启动进程，不与 `-d` 同用。要彻底移除该域名的路由和 DNS，用 `cftunnel remove wiki`，Access 应用及策略予以保留。
- **本机状态**：`list` 显示本机连接器状态、运行时 PID，以及每条路由的本地配置和运行状态。`list --json` 的 `scope` 为 `local`，每条路由包含 `enabled`、`running` 和 `state`。`running` 表示已启用且对应隧道的本机连接器进程在运行，`stopped` 表示已启用但未运行，`disabled` 表示本地已停用。未配置鉴权（`auth_mode: unconfigured`）的已启用路由在连接器停止时也显示 `stopped`。连接器运行但无法确认该路由配置，或本机连接器与配置的隧道不能匹配时，才显示 `unknown`。`status --json` 的 `cloud.state` 与 `list --json` 的连接器状态一致。
- `list` 不连接源站或 Cloudflare，不能确认隧道已连通、路由已同步或授权生效。`diagnose` 仍检查 Cloudflare API 和公开域名，但只对回环 IP 做本地端口检查，其他源站显示跳过。

## 4. 本机防护和验证

- cftunnel 不运行用户鉴权代理。Cloudflare Access 负责身份验证和策略；cloudflared 在转发到本机或其他主机前均校验云端签发的 JWT 及其应用 AUD。见 [Protect with Access](https://developers.cloudflare.com/tunnel/reference/origin-parameters/#access)。
- **Access 保护的是公开域名，不是源站直连地址。** 只将请求转发到你授权并信任的目标，转发内容可能含 Cookie、授权头和身份信息。同机优先回环监听；跨主机请用私网、防火墙或源站访问控制限制直连，只放行连接器所需的流量。检查其他域名、容器映射和 Relay 入口，cftunnel 不会替你修改它们。
- API 和隧道凭证与访问者凭证不同，在本机按需使用。不要把配置文件、令牌文件、日志或 `portable` 目录放在共享位置；Unix 下配置文件应为 `0600`，Windows 下 CLI 会检查配置目录和凭证文件的 ACL，只接受当前用户、SYSTEM 和本机管理员。不要放到共享目录。
- 自动安装 cloudflared 只接受 [Cloudflare 官方发布](https://developers.cloudflare.com/tunnel/downloads/)的资产及其 SHA-256，不走第三方镜像。对先前安装的可执行文件，请自行确认它来自可信来源。
- 请用普通用户运行 `cftunnel up`，本版本不注册特权系统服务；若已配置旧 Cloud 系统服务，先明确卸载后再切换。Windows 不从 PATH 运行 cloudflared，只用通过权限检查的本机私有目录内的版本。
- `destroy` 和 `reset` 不会在远端清理失败时丢掉 Cloud 配置；确认成功后，`reset` 只清理 Cloud 设置，保留 Relay 设置和本地文件。
- 上线确认：无登录会话不能进入应用；允许邮箱登录后可访问；未允许的账户不能访问；停用目标路由后验证该路由的新请求不可达且另一条路由正常。控制平面模拟测试不等于真实身份登录验证。

模拟联调需用 `go build -tags cftunnel_test_api` 构建专用测试程序；该程序只连接本机模拟端点，不可用于发布。正常构建固定使用 Cloudflare 官方 API。
