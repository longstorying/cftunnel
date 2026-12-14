package cmd

import (
	"bufio"
	"context"
	"fmt"
	"strings"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/qingchencloud/cftunnel/internal/service"
	"github.com/spf13/cobra"
)

func init() {
	destroyCmd.Flags().Bool("force", false, "跳过交互确认，不跳过安全检查")
	rootCmd.AddCommand(destroyCmd)
}

var destroyCmd = &cobra.Command{
	Use:   "destroy",
	Short: "删除 Cloud 隧道及其匹配的 DNS 记录，保留 Access 应用和管理凭据",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runCloudRemoval(cmd, false)
	},
}

type cloudRemovalClient interface {
	DeleteOwnedCNAME(ctx context.Context, zoneID, recordID, hostname, target string) error
	DeleteTunnel(ctx context.Context, tunnelID string) error
}

// Read strictly under the same lock as route edits. Neither command should
// discard an unreadable configuration or recursively delete a shared directory.
func runCloudRemoval(cmd *cobra.Command, reset bool) error {
	cfg, credentials, unlock, err := beginCloudEdit()
	if err != nil {
		return err
	}
	defer unlock()
	if cfg.Tunnel.ID == "" && !reset {
		return fmt.Errorf("未初始化，无隧道可删除")
	}
	if cfg.Tunnel.ID != "" {
		if cfg.Auth.AccountID != "" && credentials.AccountID != cfg.Auth.AccountID {
			return fmt.Errorf("当前账户与保存的隧道账户不一致，拒绝清理")
		}
		if err := requireCloudCredentials(credentials); err != nil {
			return err
		}
	}
	force, err := cmd.Flags().GetBool("force")
	if err != nil {
		return err
	}
	if !force {
		if cfg.Tunnel.ID != "" {
			cmd.Printf("即将删除隧道 %s (%s) 和 %d 条路由的 DNS；保留 Access 应用。\n", cfg.Tunnel.Name, cfg.Tunnel.ID, len(cfg.Routes))
		}
		if reset {
			cmd.Println("同时清除本地 Cloud 管理凭据和配置；保留独立 Relay 配置、日志及程序文件。")
		}
		cmd.Print("此操作不可恢复。确认？(y/N): ")
		input, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if !strings.EqualFold(strings.TrimSpace(input), "y") {
			cmd.Println("已取消")
			return nil
		}
	}

	stop := func(id string) error {
		if service.New().Running() {
			return fmt.Errorf("检测到系统服务仍在运行，请先执行 cftunnel uninstall")
		}
		return daemon.StopForRemoval(id)
	}
	client := cfapi.New(credentials.APIToken, credentials.AccountID)
	if err := removeCloudState(cmd.Context(), cfg, client, reset, stop, (*config.Config).Save); err != nil {
		return err
	}
	if reset {
		cmd.Println("Cloud 配置已重置，保留 Access 应用、独立 Relay 配置及其他文件。重新配置: cftunnel init")
	} else {
		cmd.Println("Cloud 隧道已删除，保留 Access 应用和管理凭据。")
	}
	return nil
}

// A previous attempt may already have removed a managed record. DNS ownership
// and deletion are verified per record. Never clear state on a partial failure.
func removeCloudState(ctx context.Context, cfg *config.Config, client cloudRemovalClient, reset bool,
	stop func(string) error, save func(*config.Config) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := cfg.Tunnel.ID
	if id == "" && (!reset || len(cfg.Routes) != 0 || cfg.Tunnel != (config.TunnelConfig{})) {
		return fmt.Errorf("缺少隧道 ID，无法确认远端状态，保留本地配置")
	}
	for _, r := range cfg.Routes {
		if r.ZoneID == "" || r.DNSRecordID == "" || config.ValidateAccessHostname(r.Hostname) != nil {
			return fmt.Errorf("路由 %s 的 DNS 信息不完整，未删除资源", r.Name)
		}
	}
	if err := stop(id); err != nil {
		return fmt.Errorf("无法确认连接器已停止，未删除远端资源和本地配置: %w", err)
	}
	if id != "" {
		for _, r := range cfg.Routes {
			if err := client.DeleteOwnedCNAME(ctx, r.ZoneID, r.DNSRecordID, r.Hostname, id+".cfargotunnel.com"); err != nil {
				return fmt.Errorf("清理 %s 的 DNS 未确认，可能已部分清理；保留本地配置，请核对后重试: %w", r.Hostname, err)
			}
		}
		if err := client.DeleteTunnel(ctx, id); err != nil {
			return fmt.Errorf("远端隧道删除未确认，DNS 可能已删除；保留本地配置，请核对后重试: %w", err)
		}
	}
	next := *cfg
	next.Tunnel = config.TunnelConfig{}
	next.Routes = nil
	if reset {
		next = config.Config{Version: 2, Relay: cfg.Relay}
	}
	if err := save(&next); err != nil {
		return fmt.Errorf("无法保存本地配置，远端清理可能已完成，请核对后重试: %w", err)
	}
	*cfg = next
	return nil
}
