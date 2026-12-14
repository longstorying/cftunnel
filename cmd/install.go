package cmd

import (
	"fmt"

	"github.com/qingchencloud/cftunnel/internal/service"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(installCmd)
	rootCmd.AddCommand(uninstallCmd)
}

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "本版本不注册特权系统服务；使用 cftunnel up",
	RunE: func(cmd *cobra.Command, args []string) error {
		return fmt.Errorf("Access-only 版本默认不注册特权系统服务，请使用普通用户运行 cftunnel up；已有旧系统服务可用 cftunnel uninstall 卸载")
	},
}

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "卸载系统服务",
	RunE: func(cmd *cobra.Command, args []string) error {
		svc := service.New()
		if err := svc.Uninstall(); err != nil {
			return fmt.Errorf("卸载服务失败: %w", err)
		}
		if err := service.RemoveTunnelTokenFile(); err != nil {
			return fmt.Errorf("系统服务已卸载，删除凭证文件失败: %w", err)
		}
		fmt.Println("系统服务已卸载")
		return nil
	},
}
