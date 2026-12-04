package sessionsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

const (
	DefaultIntervalSeconds = 300
	MinIntervalSeconds     = 30
	MaxIntervalSeconds     = 86400
	DefaultCooldownSeconds = 30
	MaxCooldownSeconds     = 3600
)

// Config stores host-side joy-maas OpenAPI session sync settings.
// Stored privately on the control host (0600) and never exposed inside the guest.
type Config struct {
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	AK              string `json:"ak"`
	SK              string `json:"sk"`
	Algorithm       string `json:"algorithm,omitempty"`
	UserID          int64  `json:"user_id"`
	IntervalSeconds int    `json:"interval_seconds,omitempty"`
	CooldownSeconds int    `json:"cooldown_seconds,omitempty"`
}

// PublicConfig is the redacted view safe for status APIs and CLI output.
type PublicConfig struct {
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	AK              string `json:"ak"`
	HasSK           bool   `json:"has_sk"`
	Algorithm       string `json:"algorithm"`
	UserID          int64  `json:"user_id"`
	IntervalSeconds int    `json:"interval_seconds"`
	CooldownSeconds int    `json:"cooldown_seconds"`
}

func (c Config) Public() PublicConfig {
	n := c.withDefaults()
	return PublicConfig{
		Enabled:         n.Enabled,
		Endpoint:        n.Endpoint,
		AK:              n.AK,
		HasSK:           n.SK != "",
		Algorithm:       n.Algorithm,
		UserID:          n.UserID,
		IntervalSeconds: n.IntervalSeconds,
		CooldownSeconds: n.CooldownSeconds,
	}
}

func (c Config) withDefaults() Config {
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	c.AK = strings.TrimSpace(c.AK)
	c.SK = strings.TrimSpace(c.SK)
	c.Algorithm = strings.ToLower(strings.TrimSpace(c.Algorithm))
	if c.Algorithm == "" {
		c.Algorithm = "sha256"
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = DefaultIntervalSeconds
	}
	if c.CooldownSeconds < 0 {
		c.CooldownSeconds = DefaultCooldownSeconds
	}
	return c
}

func (c Config) NormalizeAndValidate() (Config, error) {
	c = c.withDefaults()
	switch c.Algorithm {
	case "sha256", "md5", "crc32":
	default:
		return c, fmt.Errorf("不支持的签名算法 %q（仅支持 sha256/md5/crc32）", c.Algorithm)
	}
	if c.IntervalSeconds < MinIntervalSeconds || c.IntervalSeconds > MaxIntervalSeconds {
		return c, fmt.Errorf("同步间隔须在 %d–%d 秒之间", MinIntervalSeconds, MaxIntervalSeconds)
	}
	if c.CooldownSeconds > MaxCooldownSeconds {
		return c, fmt.Errorf("静默冷却时间不能超过 %d 秒", MaxCooldownSeconds)
	}
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return c, errors.New("JoyMaaS 地址须为有效的 http:// 或 https:// URL")
		}
	}
	if c.Enabled {
		if c.Endpoint == "" {
			return c, errors.New("启用同步时必须填写 JoyMaaS 地址")
		}
		if c.AK == "" || c.SK == "" {
			return c, errors.New("启用同步时必须填写 OpenAPI AK 和 SK")
		}
		if c.UserID <= 0 {
			return c, errors.New("启用同步时必须填写有效的 JoyMaaS 用户 ID")
		}
	}
	return c, nil
}

func ConfigPath(profileDir string) string {
	return filepath.Join(profileDir, "session-sync.json")
}

func StatePath(profileDir string) string {
	return filepath.Join(profileDir, "session-sync-state.json")
}

func LoadConfig(profileDir string) (Config, error) {
	path := ConfigPath(profileDir)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return (Config{CooldownSeconds: DefaultCooldownSeconds}).withDefaults(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("读取会话同步配置失败: %w", err)
	}
	cfg := Config{CooldownSeconds: DefaultCooldownSeconds}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("解析会话同步配置失败: %w", err)
	}
	return cfg.withDefaults(), nil
}

func SaveConfig(profileDir string, cfg Config) (Config, error) {
	normalized, err := cfg.NormalizeAndValidate()
	if err != nil {
		return normalized, err
	}
	if err := writePrivateJSON(ConfigPath(profileDir), normalized); err != nil {
		return normalized, fmt.Errorf("保存会话同步配置失败: %w", err)
	}
	return normalized, nil
}

func writePrivateJSON(filename string, value any) error {
	dir := filepath.Dir(filename)
	if err := host.EnsurePrivateDir(dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".session-sync-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = host.ProtectFile(tmpName); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	err = errors.Join(err, tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmpName, filename)
}
