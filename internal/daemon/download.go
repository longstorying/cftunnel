package daemon

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qingchencloud/cftunnel/internal/config"
)

// CloudflaredPath 返回 cloudflared 二进制路径
func CloudflaredPath() string {
	name := "cloudflared"
	if runtime.GOOS == "windows" {
		name = "cloudflared.exe"
	}
	return filepath.Join(config.Dir(), "bin", name)
}

// 已安装的二进制由用户管理。只自动下载 Cloudflare 官方 GitHub 仓库中
// 附有 SHA-256 的发行资产；不使用第三方镜像，也不运行下载到一半的文件。
func EnsureCloudflared() (string, error) {
	if err := config.PrepareDir(); err != nil {
		return "", err
	}
	path := CloudflaredPath()
	if _, err := os.Lstat(path); err == nil {
		return checkCloudflaredPath(path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	// Windows inherits arbitrary user-writable PATH entries. Require a
	// user-private cached connector (or the official verified download).
	if runtime.GOOS != "windows" {
		if p, err := exec.LookPath("cloudflared"); err == nil {
			// 系统包管理器（如 Homebrew）通常通过符号链接提供命令。
			real, err := filepath.EvalSymlinks(p)
			if err != nil {
				return "", err
			}
			return checkCloudflaredPath(real)
		}
	}
	if err := download(path); err != nil {
		return "", fmt.Errorf("无法下载并验证官方 cloudflared，请从 https://developers.cloudflare.com/tunnel/downloads/ 安装: %w", err)
	}
	return checkCloudflaredPath(path)
}

func checkCloudflaredPath(path string) (string, error) {
	if err := trustConnectorPath(path); err != nil {
		return "", err
	}
	return filepath.Abs(path)
}

const (
	releaseAPI   = "https://api.github.com/repos/cloudflare/cloudflared/releases/"
	maxAssetSize = 256 << 20
)

type releaseAsset struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

func checkAssetRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 || req.URL.Scheme != "https" || req.URL.User != nil ||
		(req.URL.Host != "release-assets.githubusercontent.com" && req.URL.Host != "objects.githubusercontent.com") {
		return fmt.Errorf("拒绝非 GitHub 官方发行资产重定向")
	}
	return nil
}

func download(dest string) error {
	filename, err := downloadFilename()
	if err != nil {
		return err
	}
	fmt.Println("正在获取并校验官方 cloudflared...")
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: checkAssetRedirect}
	resp, err := client.Get(releaseAPI + "latest")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("获取发行信息失败: HTTP %d", resp.StatusCode)
	}
	var release struct {
		Assets []releaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return fmt.Errorf("读取发行信息失败: %w", err)
	}
	for _, asset := range release.Assets {
		if asset.Name != filename {
			continue
		}
		if asset.ID <= 0 || asset.Size <= 0 || asset.Size > maxAssetSize ||
			!strings.HasPrefix(asset.Digest, "sha256:") || len(asset.Digest) != len("sha256:")+sha256.Size*2 {
			return fmt.Errorf("缺少有效的发行资产信息或 SHA-256")
		}
		// 不信任元数据中任意的下载地址，仅使用固定仓库和数字资产 ID。
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%sassets/%d", releaseAPI, asset.ID), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/octet-stream")
		binary, err := client.Do(req)
		if err != nil {
			return err
		}
		defer binary.Body.Close()
		if binary.StatusCode != http.StatusOK {
			return fmt.Errorf("获取二进制失败: HTTP %d", binary.StatusCode)
		}
		return installAsset(binary.Body, dest, asset)
	}
	return fmt.Errorf("发行包中未找到 %s", filename)
}

func installAsset(r io.Reader, dest string, asset releaseAsset) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if stat, err := os.Lstat(dir); err != nil || !stat.IsDir() || (runtime.GOOS != "windows" && stat.Mode().Perm()&0022 != 0) {
		return fmt.Errorf("cloudflared 目录不安全")
	}
	if err := config.VerifyPrivateACLPath(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, asset.Size+1))
	if err != nil {
		return err
	}
	if n != asset.Size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != asset.Digest {
		return fmt.Errorf("cloudflared 大小或 SHA-256 校验失败")
	}
	if strings.HasSuffix(asset.Name, ".tgz") {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		bin, err := os.CreateTemp(dir, ".cloudflared-*")
		if err != nil {
			return err
		}
		defer os.Remove(bin.Name())
		defer bin.Close()
		if err := extractTgz(f, bin); err != nil {
			return err
		}
		f = bin
	}
	if runtime.GOOS != "windows" {
		if err := f.Chmod(0700); err != nil {
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

func extractTgz(r io.Reader, out io.Writer) error {
	gr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("解压失败: %w", err)
	}
	defer gr.Close()
	tr := tar.NewReader(io.LimitReader(gr, maxAssetSize))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("tgz 中未找到 cloudflared")
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg && hdr.Size > 0 && filepath.Base(hdr.Name) == "cloudflared" {
			_, err := io.Copy(out, tr)
			return err
		}
	}
}

func downloadFilename() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "cloudflared-darwin-arm64.tgz", nil
	case "darwin/amd64":
		return "cloudflared-darwin-amd64.tgz", nil
	case "linux/amd64":
		return "cloudflared-linux-amd64", nil
	case "linux/arm64":
		return "cloudflared-linux-arm64", nil
	case "windows/amd64":
		return "cloudflared-windows-amd64.exe", nil
	case "windows/arm64":
		return "cloudflared-windows-amd64.exe", nil
	default:
		return "", fmt.Errorf("不支持的平台: %s/%s", runtime.GOOS, runtime.GOARCH)
	}
}
