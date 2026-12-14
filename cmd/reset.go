package cmd

import "github.com/spf13/cobra"

func init() {
	resetCmd.Flags().Bool("force", false, "跳过交互确认，不跳过安全检查")
	rootCmd.AddCommand(resetCmd)
}

var resetCmd = &cobra.Command{
	Use:   "reset",
	Short: "删除 Cloud 隧道、匹配的 DNS 和本地 Cloud 凭据；保留 Access 应用和独立 Relay 配置",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runCloudRemoval(cmd, true)
	},
}
