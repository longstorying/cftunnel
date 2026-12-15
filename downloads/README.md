# cftunnel 0.9.1 · 安装包

[源码 6b91b44](https://github.com/longstorying/cftunnel/commit/6b91b4435e7fa6ec8bba948b5ed2c5a3b1471caf) · [PR #4](https://github.com/longstorying/cftunnel/pull/4) · [SHA-256 校验清单](checksums.txt) · [使用文档](../README.md)

修正 `list`：本机连接器明确未运行时，即使路由尚未配置 Access，也会显示“未运行”，JSON 返回 `stopped`。按终端显示宽度对齐表头与数据。请在等宽字体终端中查看，窗口较窄时可拉宽窗口或用 `list --json`。

| 系统 | x64（Intel / AMD） | ARM64 |
| --- | --- | --- |
| Windows | [ZIP · 6.7 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_windows_amd64.zip) | [ZIP · 6.2 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_windows_arm64.zip) |
| Linux | [tar.gz · 6.5 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_linux_amd64.tar.gz) | [tar.gz · 6.1 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_linux_arm64.tar.gz) |
| macOS | [tar.xz · 8.8 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_darwin_amd64.tar.xz) | [tar.xz · 8.6 MB](https://github.com/longstorying/cftunnel/raw/refs/heads/packages/v0.9.1/downloads/cftunnel_darwin_arm64.tar.xz) |

## Windows

下载后先核对 SHA-256 清单里的同名文件。以 x64 为例，在下载目录打开 PowerShell：

~~~powershell
Get-FileHash .\cftunnel_windows_amd64.zip -Algorithm SHA256
~~~

确认一致，再解压到私有目录。进入解压目录后运行：

~~~powershell
.\cftunnel.exe version
.\cftunnel.exe list
.\cftunnel.exe list -h
~~~

- **覆盖升级**：先确认程序实际位置（可用 `Get-Command cftunnel.exe -All`），私下备份旧程序和配置，安排停机并停止旧进程，只用新版替换旧的 `cftunnel.exe`。如果是便携模式，保留原来的便携标记、目录和私有配置。重新运行 `cftunnel -v` 应显示 0.9.1。
- **全新安装**：可直接使用解压后的程序，不需安装 Go。这不是 MSI。可选 `Install-CurrentUser.ps1` 仅复制程序到 `%LOCALAPPDATA%\cftunnel-0.9.1`，不覆盖已有文件，不改 PATH，不注册服务。若策略禁止执行脚本，可直接运行解压后的程序。

## Linux 和 macOS

Linux 使用 `sha256sum 文件名`，macOS 使用 `shasum -a 256 文件名`。确认和清单一致后，在空目录中用 `tar -xf 文件名` 解压，运行 `./cftunnel version` 和 `./cftunnel list -h`。

## 旧路由与鉴权

多条旧路由都已启用、都未配置 Access 时，可用 `cftunnel route stop --all` 将它们全部停用，保留 DNS 和已有 Access 应用。**仅用于由本工具独占管理且允许中断的隧道**：会同步整个隧道的入口，成功后所有路由的新请求都将返回 404。只在上一步成功时继续，逐条使用 `route access` 设置允许登录的邮箱，再 `up <名称>` 启用目标路由。单条启用并不会启动连接器。权限、顺序及失败处理见 [迁移和安全说明](../docs/cloudflare-access.md#legacy-routes)。

## 安全与验证范围

- `list` 只看本地进程和配置，不确认公网可用性。替换程序不会自动配置鉴权。请查阅 [Cloudflare Access 配置说明](../docs/cloudflare-access.md)；跨主机建议使用 HTTPS，并限制源站的直连范围。
- Go 1.25.7 生产构建，未启用测试 API。六个归档都经过内容、目标架构和 SHA-256 校验。Linux x64 从打包产物运行了版本、帮助、模拟旧路由的列表和 JSON 检查。其余平台为交叉编译与归档校验，不是原生运行测试。Windows 未做发布者签名，macOS 未做 Apple 开发者签名或公证。未验证真实 Cloudflare 登录。

这些是 `packages/v0.9.1` 分支的下载文件，不是 GitHub Releases 附件，请不要把包分支合并回 `main`。
