package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(updateCmd)
}

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "提示如何安全地更新 Access-only 构建",
	RunE: func(cmd *cobra.Command, args []string) error {
		return fmt.Errorf("此构建不会下载上游 cftunnel；请从 longstorying/cftunnel 的 Access-only 源码或受信发布渠道更新")
	},
}
