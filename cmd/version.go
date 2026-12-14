package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var checkUpdate bool

func init() {
	versionCmd.Flags().BoolVar(&checkUpdate, "check", false, "说明 Access-only 版本的更新方式")
	rootCmd.AddCommand(versionCmd)
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "显示版本信息",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Printf("cftunnel %s\n", Version)
		if !checkUpdate {
			return nil
		}
		fmt.Println("此构建不检查上游版本，请从 longstorying/cftunnel 获取 Access-only 更新")
		return nil
	},
}
