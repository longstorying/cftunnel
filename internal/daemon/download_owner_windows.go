//go:build windows

package daemon

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/qingchencloud/cftunnel/internal/config"
)

func trustConnectorPath(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !parent.IsDir() {
		return fmt.Errorf("cloudflared 必须在私有普通目录内，且不能为链接")
	}
	if err := config.VerifyPrivateACLPath(filepath.Dir(path)); err != nil {
		return err
	}
	return config.VerifyPrivateACLPath(path)
}
