package cmd

import (
	"fmt"
	"strings"

	"github.com/qingchencloud/cftunnel/internal/presets"
	"github.com/spf13/cobra"
)

func init() {
	presetCmd := &cobra.Command{
		Use:     "preset [名称]",
		Aliases: []string{"scenario", "template"},
		Short:   "列出常用端口；启动时仅支持显式选择自建 Relay",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || strings.EqualFold(args[0], "list") {
				fmt.Println("可用场景:")
				for _, item := range presets.All() {
					fmt.Printf("  %-14s %-10s 端口 %-5s  (%s)\n", item.ID, item.Label, item.Port, item.Hint)
				}
				fmt.Println("仅自建中继可用: cftunnel preset frontend --relay（不经过 Cloudflare Access）")
				return nil
			}
			item, ok := presets.Find(args[0])
			if !ok {
				return fmt.Errorf("未知场景 %q，请执行 cftunnel preset list 查看可用场景", args[0])
			}
			return startQuickRelay(cmd, item.Port)
		},
	}
	bindQuickRelayFlags(presetCmd)
	rootCmd.AddCommand(presetCmd)
}
