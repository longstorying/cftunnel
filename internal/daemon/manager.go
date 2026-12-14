package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qingchencloud/cftunnel/internal/config"
)

// Legacy PID files cannot prove process ownership. Only a leased supervisor
// with live runtime state is allowed to receive a stop request.
func Stop() error {
	state, ok := CloudRuntime()
	if !ok {
		return fmt.Errorf("未找到由 cftunnel 托管的 cloudflared；系统服务请先卸载")
	}
	return stopManagedCloud(state)
}

func Running() bool {
	_, ok := CloudRuntime()
	return ok
}

func PID() int {
	state, ok := CloudRuntime()
	if !ok {
		return 0
	}
	return state.CloudflaredPID
}

// StopForRemoval must run with the route lock held. Do not treat an unreadable
// lease, a different tunnel, or a leftover runtime file as a successful stop.
func StopForRemoval(tunnelID string) error {
	if state, ok := CloudRuntime(); ok {
		if state.TunnelID != tunnelID {
			return fmt.Errorf("运行中的隧道与本地配置不一致，拒绝清理")
		}
		if err := stopManagedCloud(state); err != nil {
			return err
		}
	}
	lease, free, err := cloudLease()
	if err != nil {
		return fmt.Errorf("检查运行锁失败: %w", err)
	}
	if !free {
		return fmt.Errorf("隧道运行锁仍被占用，请确认进程已停止后重试")
	}
	defer lease.Close()
	for _, path := range []string{managedCloudPath(), filepath.Join(config.Dir(), "cloudflared.pid")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("无法确认隧道已停止，请先核对运行状态文件 %s", path)
		}
	}
	return nil
}
