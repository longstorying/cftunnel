package cmd

import (
	"fmt"
	"os"

	"github.com/qingchencloud/cftunnel/internal/quickshare"
	"github.com/qingchencloud/cftunnel/internal/relay"
	"github.com/spf13/cobra"
)

func init() {
	bindQuickRelayFlags(quickCmd)
	rootCmd.AddCommand(quickCmd)
}

var quickCmd = &cobra.Command{
	Use:   "quick <端口> --relay",
	Short: "仅供独立 Relay 使用；不支持未受 Access 保护的 Cloud Quick",
	Long:  "仅显式 --relay 可使用自建中继（不经过 Cloudflare Access）。\n如需 Cloud 模式，请使用 cftunnel wizard 或 cftunnel add。",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return startQuickRelay(cmd, args[0])
	},
}

func bindQuickRelayFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("relay", false, "显式使用自建中继，不经过 Cloudflare Access（需先 relay init）")
	cmd.Flags().String("proto", "tcp", "中继协议 (tcp/udp)")
}

func startQuickRelay(cmd *cobra.Command, port string) error {
	relayMode, _ := cmd.Flags().GetBool("relay")
	if !relayMode {
		return fmt.Errorf("已禁用未受 Access 保护的 Cloud Quick，请使用 cftunnel wizard 或 cftunnel add")
	}
	proto, _ := cmd.Flags().GetString("proto")
	if err := quickshare.RecordPort(port, "relay"); err != nil {
		fmt.Fprintf(os.Stderr, "记录最近端口失败（不影响启动）: %v\n", err)
	}
	return relay.StartQuick(port, proto)
}
