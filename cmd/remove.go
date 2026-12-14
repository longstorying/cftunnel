package cmd

import (
	"fmt"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(removeCmd)
}

var removeCmd = &cobra.Command{
	Use:   "remove <名称>",
	Short: "删除路由（清理 DNS 和 ingress，保留 Access 应用）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		cfg, credentials, unlock, err := beginCloudEdit()
		if err != nil {
			return err
		}
		defer unlock()
		route := cfg.FindRoute(name)
		if route == nil {
			return fmt.Errorf("路由 %s 不存在", name)
		}

		if err := requireCloudCredentials(credentials); err != nil {
			return err
		}
		client := cfapi.New(credentials.APIToken, credentials.AccountID)
		ctx := cmd.Context()

		// 先停用目标，避免 DNS 清理或最后一次同步失败时仍有可用的旧规则。
		if err := setRouteEnabled(ctx, client, cfg, name, false, cfg.Save); err != nil {
			return err
		}
		if route.DNSRecordID == "" || route.ZoneID == "" {
			return fmt.Errorf("路由已停用并保留配置，缺少 DNS 信息，无法确认记录归属")
		}
		fmt.Printf("正在删除 DNS 记录 %s...\n", route.Hostname)
		if err := client.DeleteOwnedCNAME(ctx, route.ZoneID, route.DNSRecordID, route.Hostname, cfg.Tunnel.ID+".cfargotunnel.com"); err != nil {
			return fmt.Errorf("路由已停用并保留配置，DNS 删除未确认，请核对后重试: %w", err)
		}

		cfg.RemoveRoute(name)
		if err := cfg.Save(); err != nil {
			return err
		}

		// 推送 ingress 配置到远端
		fmt.Println("正在同步 ingress 配置...")
		if err := pushIngress(client, ctx, cfg); err != nil {
			return fmt.Errorf("路由已从本地删除，远端 404 规则清理失败: %w", err)
		}

		fmt.Printf("路由 %s 已删除\n", name)
		return nil
	},
}
