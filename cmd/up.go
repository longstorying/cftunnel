package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(newUpCommand())
}

func newUpCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up [路由名称]",
		Short: "在前台启动 Cloud 隧道，-d 后台运行；指定名称只启用单条路由",
		Long: "不带名称时默认前台运行并显示 cloudflared 日志，按 Ctrl+C 停止。\n" +
			"使用 -d 或 --detach 在后台运行，使用 cftunnel logs -f 跟踪日志。\n" +
			"指定路由名时只启用该路由，不启动整个隧道，不能与 -d 同用。",
		Example: "  cftunnel up\n  cftunnel up -d\n  cftunnel up wiki",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
				return err
			}
			if len(args) > 0 && cmd.Flags().Changed("detach") {
				return fmt.Errorf("-d / --detach 只用于后台启动整个隧道；启用单条路由请用 cftunnel up <路由名称>")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return changeRoute(cmd.Context(), args[0], true)
			}
			detach, err := cmd.Flags().GetBool("detach")
			if err != nil {
				return err
			}
			if !detach {
				return runCloudSupervisor(cmd, true)
			}
			cfg, err := loadCloudStartupConfig()
			if err != nil {
				return err
			}
			return launchCloudRunner(cfg)
		},
	}
	cmd.Flags().BoolP("detach", "d", false, "在后台运行整个 Cloud 隧道")
	return cmd
}
