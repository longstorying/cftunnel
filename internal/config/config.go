package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Version     int               `yaml:"version"`
	Auth        AuthConfig        `yaml:"auth"`
	Tunnel      TunnelConfig      `yaml:"tunnel"`
	Routes      []RouteConfig     `yaml:"routes"`
	Relay       RelayConfig       `yaml:"relay,omitempty"`
	Cloudflared CloudflaredConfig `yaml:"cloudflared"`
	SelfUpdate  SelfUpdateConfig  `yaml:"self_update"`

	// Load() 的环境变量覆盖只在内存生效；任何通过 Save() 的后续编辑都不应泄漏这些值。
	env *envOverlay
}

type AuthConfig struct {
	APIToken  string `yaml:"api_token"`
	AccountID string `yaml:"account_id"`
}

type TunnelConfig struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Token string `yaml:"token"`
}

type RouteConfig struct {
	Name        string        `yaml:"name"`
	Hostname    string        `yaml:"hostname"`
	Service     string        `yaml:"service"`
	ZoneID      string        `yaml:"zone_id"`
	DNSRecordID string        `yaml:"dns_record_id"`
	Access      *AccessConfig `yaml:"access,omitempty"`
	Disabled    bool          `yaml:"disabled,omitempty"`
}

// RelayConfig 中继模式配置
type RelayConfig struct {
	Server string      `yaml:"server,omitempty"`
	Token  string      `yaml:"token,omitempty"`
	Rules  []RelayRule `yaml:"rules,omitempty"`
}

// RelayRule 中继穿透规则
type RelayRule struct {
	Name       string `yaml:"name"`
	Proto      string `yaml:"proto"`              // tcp/udp/http/https/stcp
	LocalIP    string `yaml:"local_ip,omitempty"` // 默认 127.0.0.1
	LocalPort  int    `yaml:"local_port"`
	RemotePort int    `yaml:"remote_port,omitempty"` // HTTP 模式可选
	Domain     string `yaml:"domain,omitempty"`      // HTTP 模式用
}

type CloudflaredConfig struct {
	Path       string `yaml:"path"`
	AutoUpdate bool   `yaml:"auto_update"`
}

type SelfUpdateConfig struct {
	AutoCheck bool `yaml:"auto_check"` // 启动时自动检查 cftunnel 更新
}

var (
	dirOnce    sync.Once
	dirPath    string
	isPortable bool
)

// Dir 返回配置目录路径
// 便携模式：程序同级目录存在 portable 文件时，使用程序所在目录
// 普通模式：~/.cftunnel/
func Dir() string {
	dirOnce.Do(func() {
		if exe, err := os.Executable(); err == nil {
			if real, err := filepath.EvalSymlinks(exe); err == nil {
				exeDir := filepath.Dir(real)
				if _, err := os.Stat(filepath.Join(exeDir, "portable")); err == nil {
					dirPath = exeDir
					isPortable = true
					return
				}
			}
		}
		home, _ := os.UserHomeDir()
		dirPath = filepath.Join(home, ".cftunnel")
	})
	return dirPath
}

// Portable 返回当前是否处于便携模式
func Portable() bool {
	Dir() // 确保 dirOnce 已执行
	return isPortable
}

func Path() string {
	return filepath.Join(Dir(), "config.yml")
}

func Load() (*Config, error) {
	cfg, err := loadFile()
	if err != nil {
		return nil, err
	}
	cfg.applyEnvOverrides()
	return cfg, nil
}

// LoadForCloudEdit 将临时的环境变量凭据和待写回的配置分开。
func LoadForCloudEdit() (*Config, AuthConfig, error) {
	cfg, err := loadFile()
	if err != nil {
		return nil, AuthConfig{}, err
	}
	runtime := *cfg
	runtime.applyEnvOverrides()
	return cfg, runtime.Auth, nil
}

// 不接受可被其他用户替换的配置目录，也不跟随配置文件或数据目录的符号链接。
// Windows 的权限取决于目录继承的 ACL，不能依赖 POSIX 权限位。
func checkDir() error {
	info, err := os.Lstat(Dir())
	if err != nil {
		return err
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0) {
		return fmt.Errorf("配置目录必须为不可被其他用户写入的普通目录: %s", Dir())
	}
	return VerifyPrivateACLPath(Dir())
}

// PrepareDir creates and checks the runtime directory before lock, state and secret writes.
func PrepareDir() error {
	if err := ensureConfigDir(Dir()); err != nil {
		return err
	}
	return checkDir()
}

// VerifySecretFile checks the actual open file, not just its filename.
func VerifySecretFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return fmt.Errorf("凭证须为仅所有者可访问的普通文件")
	}
	return verifySecretFileACL(f)
}

func loadFile() (*Config, error) {
	if err := checkDir(); err != nil {
		if os.IsNotExist(err) {
			return defaultConfig(), nil
		}
		return nil, err
	}
	info, err := os.Lstat(Path())
	if err != nil {
		if os.IsNotExist(err) {
			return defaultConfig(), nil
		}
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("配置文件须为仅所有者可读写的普通文件（Unix: chmod 600 %s）", Path())
	}
	f, err := os.Open(Path())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Mode() != info.Mode() {
		return nil, fmt.Errorf("读取时配置文件已被替换或更改权限")
	}
	if err := VerifySecretFile(f); err != nil {
		return nil, fmt.Errorf("拒绝读取不安全的 config.yml: %w", err)
	}
	var cfg *Config
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil || cfg == nil {
		// YAML 错误可能带有凭据的原文，不能直接打印。
		return nil, fmt.Errorf("config.yml 格式无效或含旧字段；不再支持路由 auth，请先备份并用 Access-only 配置重建")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("config.yml 只允许单份 YAML 配置")
	}
	return cfg, nil
}

func defaultConfig() *Config {
	return &Config{
		Version: 2,
	}
}

type envValues struct {
	auth          AuthConfig
	server, token string
}

func (c *Config) credentials() envValues {
	return envValues{c.Auth, c.Relay.Server, c.Relay.Token}
}

type envOverlay struct {
	disk, runtime envValues
}

// applyEnvOverrides 用环境变量覆盖配置（CI/CD 和 Docker 场景）
func (c *Config) applyEnvOverrides() {
	disk := c.credentials()
	if v := os.Getenv("CFTUNNEL_API_TOKEN"); v != "" {
		c.Auth.APIToken = v
	}
	if v := os.Getenv("CFTUNNEL_ACCOUNT_ID"); v != "" {
		c.Auth.AccountID = v
	}
	if v := os.Getenv("CFTUNNEL_RELAY_SERVER"); v != "" {
		c.Relay.Server = v
	}
	if v := os.Getenv("CFTUNNEL_RELAY_TOKEN"); v != "" {
		c.Relay.Token = v
	}
	if current := c.credentials(); current != disk {
		c.env = &envOverlay{disk, current}
	}
}

// 为保留的 Relay 命令等处理 Load 后的保存，不把临时环境变量写入磁盘。
func (c Config) persisted() Config {
	if e := c.env; e != nil {
		if c.Auth.APIToken == e.runtime.auth.APIToken {
			c.Auth.APIToken = e.disk.auth.APIToken
		}
		if c.Auth.AccountID == e.runtime.auth.AccountID {
			c.Auth.AccountID = e.disk.auth.AccountID
		}
		if c.Relay.Server == e.runtime.server {
			c.Relay.Server = e.disk.server
		}
		if c.Relay.Token == e.runtime.token {
			c.Relay.Token = e.disk.token
		}
	}
	return c
}

func (c *Config) Save() error {
	if err := PrepareDir(); err != nil {
		return err
	}
	data, err := yaml.Marshal(c.persisted())
	if err != nil {
		return err
	}
	// 先完整写入同目录的 0600 临时文件，再替换旧文件。
	tmp, err := os.CreateTemp(Dir(), ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := protectConfigFile(tmp); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("无法保护配置凭证: %w", err)
	}
	if err := VerifySecretFile(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), Path())
}

func (c *Config) FindRoute(name string) *RouteConfig {
	for i := range c.Routes {
		if c.Routes[i].Name == name {
			return &c.Routes[i]
		}
	}
	return nil
}

func (c *Config) RemoveRoute(name string) bool {
	for i, r := range c.Routes {
		if r.Name == name {
			c.Routes = append(c.Routes[:i], c.Routes[i+1:]...)
			return true
		}
	}
	return false
}

// FindRelayRule 查找中继规则
func (c *Config) FindRelayRule(name string) *RelayRule {
	for i := range c.Relay.Rules {
		if c.Relay.Rules[i].Name == name {
			return &c.Relay.Rules[i]
		}
	}
	return nil
}

// RemoveRelayRule 删除中继规则
func (c *Config) RemoveRelayRule(name string) bool {
	for i, r := range c.Relay.Rules {
		if r.Name == name {
			c.Relay.Rules = append(c.Relay.Rules[:i], c.Relay.Rules[i+1:]...)
			return true
		}
	}
	return false
}
