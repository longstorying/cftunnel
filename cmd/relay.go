package cmd

import (
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/spf13/cobra"
)

var relayCmd = &cobra.Command{
	Use:   "relay",
	Short: "中继模式 — 自建服务器全协议穿透（TCP/UDP/HTTP/...）",
	Long:  "通过自建中继服务器实现全协议穿透，支持 TCP、UDP、HTTP、HTTPS、STCP 等。\n需要一台公网服务器运行 frps 服务端。",
}

func init() {
	rootCmd.AddCommand(relayCmd)
}

// Relay 与 Cloud 共用 config.yml。写入前必须先持有同一把锁，再读取最新快照，
// 防止并发的 Relay 保存操作把已经停用的 Cloud 路由写回启用状态。
func beginRelayEdit() (*config.Config, func(), error) {
	lock, err := daemon.AcquireRouteLock()
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		_ = lock.Close()
		return nil, nil, err
	}
	return cfg, func() { _ = lock.Close() }, nil
}
