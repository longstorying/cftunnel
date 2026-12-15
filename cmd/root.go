package cmd

import (
	"fmt"
	"os"

	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

var Version = "dev"

var rootCmd = &cobra.Command{
	Use:   "cftunnel",
	Short: "Cloudflare Access-only Tunnel 管理工具",
	Example: "  cftunnel list                     # 查看本机路由、鉴权和运行状态\n" +
		"  cftunnel route access -h          # 查看邮箱白名单的设置示例\n" +
		"  cftunnel up                       # 前台运行；按 Ctrl+C 停止\n" +
		"  cftunnel up -d                    # 改为后台运行（与前台二选一）\n" +
		"  cftunnel down wiki                # 停用单条路由，不停止连接器",
	Version: Version,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		checkWindowsVersion()
		if config.Portable() {
			fmt.Fprintf(os.Stderr, "[便携模式] 数据目录: %s\n", config.Dir())
		}
	},
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
