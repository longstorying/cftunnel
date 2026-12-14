//go:build !windows

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func trustConnectorPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for p, isFile := abs, true; ; isFile = false {
		s, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st, ok := s.Sys().(*syscall.Stat_t)
		if !ok || (st.Uid != 0 && st.Uid != uint32(os.Geteuid())) {
			return fmt.Errorf("cloudflared 路径不属于当前用户或系统管理员")
		}
		shared := s.Mode().Perm()&0022 != 0
		if isFile {
			if !s.Mode().IsRegular() || shared || s.Mode().Perm()&0111 == 0 {
				return fmt.Errorf("cloudflared 必须是不可被其他用户写入的普通可执行文件")
			}
		} else if !s.IsDir() || shared && (st.Uid != 0 || s.Mode()&os.ModeSticky == 0) {
			return fmt.Errorf("cloudflared 的父目录必须受信任且不可被其他用户替换")
		}
		up := filepath.Dir(p)
		if up == p {
			return nil
		}
		p = up
	}
}
