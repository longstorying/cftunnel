package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qingchencloud/cftunnel/internal/config"
)

const serviceTokenFilename = "cloudflared-service.token"

func WriteTunnelTokenFile(token string) (string, error) {
	return writeTunnelTokenFile(config.Dir(), token)
}

func writeTunnelTokenFile(dir, token string) (string, error) {
	if token == "" || strings.ContainsAny(token, "\r\n\x00") {
		return "", errors.New("隧道凭证为空或无效")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("隧道凭证目录必须是普通目录")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("隧道凭证目录 %s 必须仅供当前用户访问 (0700)", dir)
	}
	final := filepath.Join(dir, serviceTokenFilename)
	if st, err := os.Lstat(final); err == nil && !st.Mode().IsRegular() {
		return "", errors.New("隧道凭证路径必须是普通文件")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".cloudflared-token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(token)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", err
	}
	if err := os.Rename(f.Name(), final); err != nil {
		return "", err
	}
	return final, nil
}

func RemoveTunnelTokenFile() error {
	err := os.Remove(filepath.Join(config.Dir(), serviceTokenFilename))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
