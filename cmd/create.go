package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(createCmd)
}

var createCmd = &cobra.Command{
	Use:   "create <隧道名称>",
	Short: "创建命名 Cloudflare Tunnel（不发布路由）",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, credentials, unlock, err := beginCloudEdit()
		if err != nil {
			return err
		}
		defer unlock()
		if err := requireCloudCredentials(credentials); err != nil {
			return err
		}
		client := cfapi.New(credentials.APIToken, credentials.AccountID)
		if err := createCloudTunnel(cmd.Context(), client, cfg, args[0]); err != nil {
			return err
		}
		fmt.Println("下一步: cftunnel add <名称> <端口> --domain <域名> --allow-email <邮箱>")
		return nil
	},
}

func createCloudTunnel(ctx context.Context, client *cfapi.Client, cfg *config.Config, name string) error {
	if cfg.Tunnel.ID != "" {
		return fmt.Errorf("已存在隧道 %s (%s)", cfg.Tunnel.Name, cfg.Tunnel.ID)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("隧道名称不能为空")
	}
	tunnel, err := client.CreateTunnel(ctx, name)
	if err != nil {
		return fmt.Errorf("创建隧道失败: %w", err)
	}
	if tunnel == nil || tunnel.ID == "" {
		return fmt.Errorf("未收到隧道 ID，请核对 Cloudflare 中的隧道状态")
	}
	token, err := client.GetTunnelToken(ctx, tunnel.ID)
	if err != nil || strings.TrimSpace(token) == "" {
		return fmt.Errorf("隧道 %s 已创建，但未取得运行令牌；未发布路由，请核对授权", tunnel.ID)
	}
	cfg.Tunnel = config.TunnelConfig{ID: tunnel.ID, Name: name, Token: token}
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("隧道 %s 已创建，但保存本地配置失败: %w", tunnel.ID, err)
	}
	fmt.Printf("隧道已创建: %s (%s)\n", name, tunnel.ID)
	return nil
}
