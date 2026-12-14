package cmd

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode"

	"github.com/charmbracelet/huh"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

const cloudSetupHelp = "需要已有 Cloudflare 账户、可用域名、Zero Trust 组织及其登录方式。\n" +
	"API Token 需限定到目标账户和域名，授予 Cloudflare Tunnel Write、Zone Read、DNS Write、\n" +
	"Access: Apps and Policies Write，以及 Access: Organizations, Identity Providers, and Groups Read。\n" +
	"可通过 CFTUNNEL_API_TOKEN / CFTUNNEL_ACCOUNT_ID 临时提供管理凭据，环境变量中的值不会写入配置。"

func init() {
	initCmd.Flags().String("token-file", "", "从私有文件导入 Cloudflare API Token（Unix: chmod 600）；不指定则隐藏输入")
	initCmd.Flags().String("account", "", "Cloudflare 账户 ID")
	rootCmd.AddCommand(initCmd)
}

var initCmd = &cobra.Command{
	Use:     "init",
	Short:   "配置管理隧道、DNS 和 Cloudflare Access 的 API 凭据",
	Long:    cloudSetupHelp + "\n交互输入或文件导入的管理凭据将保存在本地配置，请保护配置目录和 Windows ACL。",
	Example: "  cftunnel init --account <账户ID>\n  cftunnel init --account <账户ID> --token-file <私有令牌文件>",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, credentials, unlock, err := beginCloudEdit()
		if err != nil {
			return err
		}
		defer unlock()
		fmt.Println(cloudSetupHelp)
		account, _ := cmd.Flags().GetString("account")
		tokenFile, _ := cmd.Flags().GetString("token-file")
		if strings.TrimSpace(account) != "" {
			account = strings.TrimSpace(account)
			if v := os.Getenv("CFTUNNEL_ACCOUNT_ID"); v != "" && v != account {
				return fmt.Errorf("指定账户与 CFTUNNEL_ACCOUNT_ID 不一致")
			}
			if cfg.Tunnel.ID != "" && cfg.Auth.AccountID != "" && cfg.Auth.AccountID != account {
				return fmt.Errorf("已有隧道时不允许改绑另一账户")
			}
			cfg.Auth.AccountID, credentials.AccountID = account, account
		}
		if cmd.Flags().Changed("token-file") {
			if os.Getenv("CFTUNNEL_API_TOKEN") != "" {
				return fmt.Errorf("不能同时指定 --token-file 和 CFTUNNEL_API_TOKEN")
			}
			token, err := readAPITokenFile(tokenFile)
			if err != nil {
				return err
			}
			cfg.Auth.APIToken, credentials.APIToken = token, token
		} else if os.Getenv("CFTUNNEL_API_TOKEN") == "" {
			// Running init again must permit rotation rather than silently
			// accepting an old API token from disk.
			credentials.APIToken = ""
		}
		if err := promptCloudCredentials(cfg, &credentials); err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Println("配置已保存（环境凭据仅本次进程可用）。下一步: cftunnel create <隧道名称>")
		return nil
	},
}

func requireCloudCredentials(auth config.AuthConfig) error {
	if strings.TrimSpace(auth.AccountID) == "" || strings.TrimSpace(auth.APIToken) == "" {
		return fmt.Errorf("需要账户 ID 和 API Token；请执行 cftunnel init 或设置 CFTUNNEL_ACCOUNT_ID 和 CFTUNNEL_API_TOKEN")
	}
	if strings.ContainsAny(auth.AccountID, "/\\?#%") || strings.Contains(auth.AccountID, "..") ||
		strings.ContainsFunc(auth.AccountID+auth.APIToken, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("账户 ID 或 API Token 格式无效")
	}
	return nil
}

// Never copy runtime credentials inherited from the environment into cfg.
func promptCloudCredentials(cfg *config.Config, credentials *config.AuthConfig) error {
	if credentials.AccountID == "" {
		var account string
		if err := huh.NewInput().Title("Cloudflare 账户 ID").Value(&account).Run(); err != nil {
			return err
		}
		credentials.AccountID = strings.TrimSpace(account)
		cfg.Auth.AccountID = credentials.AccountID
	}
	if credentials.APIToken == "" {
		var token string
		if err := huh.NewInput().Title("Cloudflare API Token").EchoMode(huh.EchoModePassword).Value(&token).Run(); err != nil {
			return err
		}
		credentials.APIToken = strings.TrimSpace(token)
		cfg.Auth.APIToken = credentials.APIToken
	}
	return requireCloudCredentials(*credentials)
}

func readAPITokenFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("无法读取 API Token 文件: %w", err)
	}
	private := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0)
	}
	if !private(info) {
		return "", fmt.Errorf("API Token 文件须为私有普通文件（Unix: chmod 600）")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !private(actual) {
		return "", fmt.Errorf("API Token 文件在读取时已更改")
	}
	if err := config.VerifySecretFile(f); err != nil {
		return "", fmt.Errorf("API Token 文件权限不安全: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if len(data) > 4096 || token == "" || strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", fmt.Errorf("请提供仅包含一条有效 API Token 的私有文件")
	}
	return token, nil
}
