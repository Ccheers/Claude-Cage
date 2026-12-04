package sessionsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

const (
	DefaultEndpoint        = "https://joymaas-internal.123u.com"
	DefaultIntervalSeconds = 300
	MinIntervalSeconds     = 30
	MaxIntervalSeconds     = 86400
	DefaultCooldownSeconds = 30
	MaxCooldownSeconds     = 3600
	TokenRefreshLeadTime   = 7 * 24 * time.Hour
)

// DefaultJoyMaasEndpoint returns the built-in JoyMaaS base URL, allowing
// CAGE_JOYMAAS_ENDPOINT to override it for staging/testing.
func DefaultJoyMaasEndpoint() string {
	if env := strings.TrimRight(strings.TrimSpace(os.Getenv("CAGE_JOYMAAS_ENDPOINT")), "/"); env != "" {
		return env
	}
	return DefaultEndpoint
}

// Config stores host-side joy-maas session sync credentials (OAuth JWT preferred;
// optional AK/SK retained for headless CLI compatibility).
// Stored privately on the control host (0600) and never exposed inside the guest.
type Config struct {
	Enabled         bool      `json:"enabled"`
	Endpoint        string    `json:"endpoint"`
	Token           string    `json:"token,omitempty"`
	TokenExpiresAt  time.Time `json:"token_expires_at,omitempty"`
	UserName        string    `json:"user_name,omitempty"`
	UserEmail       string    `json:"user_email,omitempty"`
	AK              string    `json:"ak,omitempty"`
	SK              string    `json:"sk,omitempty"`
	Algorithm       string    `json:"algorithm,omitempty"`
	UserID          int64     `json:"user_id"`
	IntervalSeconds int       `json:"interval_seconds,omitempty"`
	CooldownSeconds int       `json:"cooldown_seconds,omitempty"`
}

// PublicConfig is the redacted view safe for status APIs and CLI output.
type PublicConfig struct {
	Enabled         bool       `json:"enabled"`
	Authenticated   bool       `json:"authenticated"`
	Endpoint        string     `json:"endpoint"`
	UserID          int64      `json:"user_id"`
	UserName        string     `json:"user_name,omitempty"`
	UserEmail       string     `json:"user_email,omitempty"`
	TokenExpiresAt  *time.Time `json:"token_expires_at,omitempty"`
	AK              string     `json:"ak,omitempty"`
	HasSK           bool       `json:"has_sk,omitempty"`
	Algorithm       string     `json:"algorithm,omitempty"`
	IntervalSeconds int        `json:"interval_seconds"`
	CooldownSeconds int        `json:"cooldown_seconds"`
}

func (c Config) HasValidOAuth(now time.Time) bool {
	if c.Token == "" || c.UserID <= 0 {
		return false
	}
	return c.TokenExpiresAt.IsZero() || now.Before(c.TokenExpiresAt)
}

func (c Config) HasAuth(now time.Time) bool {
	if c.HasValidOAuth(now) {
		return true
	}
	return c.AK != "" && c.SK != "" && c.UserID > 0
}

func (c Config) Public() PublicConfig {
	n := c.withDefaults()
	var exp *time.Time
	if !n.TokenExpiresAt.IsZero() {
		t := n.TokenExpiresAt.UTC()
		exp = &t
	}
	return PublicConfig{
		Enabled:         true,
		Authenticated:   n.HasValidOAuth(time.Now()),
		Endpoint:        n.Endpoint,
		UserID:          n.UserID,
		UserName:        n.UserName,
		UserEmail:       n.UserEmail,
		TokenExpiresAt:  exp,
		AK:              n.AK,
		HasSK:           n.SK != "",
		Algorithm:       n.Algorithm,
		IntervalSeconds: n.IntervalSeconds,
		CooldownSeconds: n.CooldownSeconds,
	}
}

func (c Config) withDefaults() Config {
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	if c.Endpoint == "" {
		c.Endpoint = DefaultJoyMaasEndpoint()
	}
	c.Token = strings.TrimSpace(c.Token)
	c.AK = strings.TrimSpace(c.AK)
	c.SK = strings.TrimSpace(c.SK)
	c.Algorithm = strings.ToLower(strings.TrimSpace(c.Algorithm))
	if c.Algorithm == "" {
		c.Algorithm = "sha256"
	}
	// Sync is always enabled on a fixed 300s interval.
	c.Enabled = true
	c.IntervalSeconds = DefaultIntervalSeconds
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
	if c.CooldownSeconds > MaxCooldownSeconds {
		return c, fmt.Errorf("静默冷却时间不能超过 %d 秒", MaxCooldownSeconds)
	}
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return c, errors.New("JoyMaaS 地址须为有效的 http:// 或 https:// URL")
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
