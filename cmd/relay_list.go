package cmd

import (
	"bufio"
	"fmt"
	"io"

	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	relayCmd.AddCommand(relayListCmd)
}

var relayListCmd = &cobra.Command{
	Use:   "list",
	Short: "列出所有中继穿透规则",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		return writeRelayRuleList(cmd.OutOrStdout(), cfg.Relay.Rules)
	},
}

func writeRelayRuleList(w io.Writer, rules []config.RelayRule) error {
	out := buildRelayList(rules, false)
	if out == nil {
		_, err := fmt.Fprintln(w, "暂无中继规则")
		return err
	}
	b := bufio.NewWriter(w)
	writeRelayTable(b, out.Rules)
	return b.Flush()
}
