package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/qingchencloud/cftunnel/internal/service"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(cloudRunnerCmd)
}

func launchCloudRunner(cfg *config.Config) error {
	if cfg.Tunnel.ID == "" || cfg.Tunnel.Token == "" {
		return fmt.Errorf("请先运行 cftunnel init && cftunnel create <名称>")
	}
	if daemon.Running() || service.New().Running() {
		return fmt.Errorf("cloudflared 已在运行；请先停止已有进程或卸载系统服务")
	}
	if _, err := daemon.EnsureCloudflared(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := logFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	log, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	child := exec.Command(exe, "cloud-runner")
	daemon.DetachCloudSupervisor(child)
	child.Stdout, child.Stderr = log, log
	if err := child.Start(); err != nil {
		return fmt.Errorf("启动隧道管理进程失败: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return fmt.Errorf("隧道启动失败，请查看 cftunnel logs")
		case <-timer.C:
			// Allow bounded startup to finish rather than killing a supervisor
			// which might already own a cloudflared child.
			return fmt.Errorf("等待隧道启动超时，请查看 cftunnel status 和 cftunnel logs")
		case <-ticker.C:
			if state, ok := daemon.CloudRuntime(); ok && state.SupervisorPID == child.Process.Pid {
				fmt.Printf("cloudflared 已启动 (PID: %d)\n", state.CloudflaredPID)
				return nil
			}
		}
	}
}

var cloudRunnerCmd = &cobra.Command{
	Use:    "cloud-runner",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runCloudSupervisor(cmd, false)
	},
}

func loadCloudStartupConfig() (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if err := requireCloudCredentials(cfg.Auth); err != nil {
		return nil, err
	}
	if cfg.Tunnel.ID == "" || cfg.Tunnel.Token == "" {
		return nil, fmt.Errorf("请先运行 cftunnel init && cftunnel create <名称>")
	}
	if _, err := ingressRules(cfg.Routes); err != nil {
		return nil, err
	}
	return cfg, nil
}

// The foreground command itself owns the same runtime lease and state file as
// the detached supervisor. Never hold the route-edit lock for the session.
func runCloudSupervisor(cmd *cobra.Command, foreground bool) error {
	lock, err := daemon.AcquireRouteLock()
	if err != nil {
		return err
	}
	release := func() {
		if lock != nil {
			_ = lock.Close()
			lock = nil
		}
	}
	defer release()
	if daemon.Running() || service.New().Running() {
		return fmt.Errorf("cloudflared 已在运行")
	}
	cfg, err := loadCloudStartupConfig()
	if err != nil {
		return err
	}
	bin, err := daemon.EnsureCloudflared()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	push := func() error {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return pushVerifiedStartup(ctx, cfapi.New(cfg.Auth.APIToken, cfg.Auth.AccountID), cfg)
	}
	ready := func() {
		release()
		if foreground {
			cmd.Println("cloudflared 已在前台启动；按 Ctrl+C 停止隧道")
		}
	}
	err = daemon.RunManagedCloud(ctx, bin, cfg.Tunnel.ID, cfg.Tunnel.Token, push, ready, cmd.OutOrStdout())
	// A terminal interrupt can reach the child and supervisor together. A
	// requested shutdown should not surface as a connector failure.
	var exitErr *exec.ExitError
	if ctx.Err() == context.Canceled && errors.As(err, &exitErr) {
		return nil
	}
	return err
}
