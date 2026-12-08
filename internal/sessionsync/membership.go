package sessionsync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MembershipProxy mirrors JoyMaaS GET /api/auth/membership/accounts proxy payload.
// Username/Password are populated only when include_proxy_credentials=1 is requested.
type MembershipProxy struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Scheme         string `json:"scheme"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	URL            string `json:"url"`
	HasCredentials bool   `json:"has_credentials"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
}

// Sanitized returns a copy with credentials stripped, safe for UI display and disk cache.
func (p *MembershipProxy) Sanitized() *MembershipProxy {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Username = ""
	cp.Password = ""
	return &cp
}

// MembershipAccount mirrors a single user-assigned membership account from JoyMaaS.
type MembershipAccount struct {
	ID                    int64            `json:"id"`
	Name                  string           `json:"name"`
	AccountType           string           `json:"account_type"` // claude | openai | gemini
	LoginEmail            string           `json:"login_email"`
	PlanNote              string           `json:"plan_note"`
	SubscriptionExpiresOn string           `json:"subscription_expires_on"`
	Enabled               bool             `json:"enabled"`
	HasPassword           bool             `json:"has_password"`
	HasEmailTOTP          bool             `json:"has_email_totp"`
	HasServiceTOTP        bool             `json:"has_service_totp"`
	Proxy                 *MembershipProxy `json:"proxy,omitempty"`
}

// MembershipList is returned by GET /api/auth/membership/accounts.
type MembershipList struct {
	Version string              `json:"version"`
	List    []MembershipAccount `json:"list"`
}

type MembershipCode struct {
	Code      string `json:"code"`
	ExpiresAt int64  `json:"expires_at"`
	Period    int    `json:"period"`
}

type MembershipTOTPCodes struct {
	ServerTime int64           `json:"server_time"`
	Email      *MembershipCode `json:"email"`
	Service    *MembershipCode `json:"service"`
}

// EnsureFreshOAuthToken silently refreshes the stored JoyMaaS JWT when it is
// within TokenRefreshLeadTime of expiring, persisting the refreshed token.
func (c *OpenAPIClient) EnsureFreshOAuthToken(ctx context.Context, profile string, cfg Config) Config {
	cfg = cfg.withDefaults()
	now := time.Now()
	if !cfg.HasValidOAuth(now) || cfg.TokenExpiresAt.IsZero() {
		return cfg
	}
	if time.Until(cfg.TokenExpiresAt) >= TokenRefreshLeadTime {
		return cfg
	}
	refreshed, err := c.RefreshToken(ctx, cfg.Endpoint, cfg.Token)
	if err != nil {
		return cfg
	}
	cfg.Token = refreshed.Token
	cfg.TokenExpiresAt = refreshed.ExpiresAt
	if refreshed.User.Name != "" {
		cfg.UserName = refreshed.User.Name
	}
	if refreshed.User.Email != "" {
		cfg.UserEmail = refreshed.User.Email
	}
	if profile != "" {
		_, _ = SaveConfig(profile, cfg)
	}
	return cfg
}

// FetchMemberships queries JoyMaaS for the current JWT user's assigned membership accounts and proxies.
func (c *OpenAPIClient) FetchMemberships(ctx context.Context, cfg Config, includeProxyCredentials bool) (MembershipList, error) {
	cfg = cfg.withDefaults()
	if !cfg.HasValidOAuth(time.Now()) {
		return MembershipList{}, fmt.Errorf("未登录 JoyMaaS 或登录态已过期")
	}
	path := "/api/auth/membership/accounts"
	if includeProxyCredentials {
		path += "?include_proxy_credentials=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Endpoint, "/")+path, nil)
	if err != nil {
		return MembershipList{}, err
	}
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: cfg.Token})

	resp, err := c.http.Do(req)
	if err != nil {
		return MembershipList{}, fmt.Errorf("请求 JoyMaaS 会员接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return MembershipList{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return MembershipList{}, fmt.Errorf("JoyMaaS 会员接口返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out MembershipList
	if err := json.Unmarshal(body, &out); err != nil {
		return MembershipList{}, fmt.Errorf("解析 JoyMaaS 会员响应失败: %w", err)
	}
	if out.List == nil {
		out.List = []MembershipAccount{}
	}
	return out, nil
}

// RevealMembershipPassword fetches the plaintext password for a single assigned membership account on demand.
func (c *OpenAPIClient) RevealMembershipPassword(ctx context.Context, cfg Config, accountID int64) (string, error) {
	cfg = cfg.withDefaults()
	if !cfg.HasValidOAuth(time.Now()) {
		return "", fmt.Errorf("未登录 JoyMaaS 或登录态已过期")
	}
	if accountID <= 0 {
		return "", fmt.Errorf("无效的会员账号 ID")
	}
	endpoint := strings.TrimRight(cfg.Endpoint, "/") + "/api/auth/membership/accounts/" + strconv.FormatInt(accountID, 10) + "/password/reveal"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: cfg.Token})

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("获取会员密码失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取会员密码返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("解析会员密码响应失败: %w", err)
	}
	return out.Password, nil
}

// FetchMembershipTOTP fetches real-time TOTP codes for a single assigned membership account on demand.
func (c *OpenAPIClient) FetchMembershipTOTP(ctx context.Context, cfg Config, accountID int64) (MembershipTOTPCodes, error) {
	cfg = cfg.withDefaults()
	if !cfg.HasValidOAuth(time.Now()) {
		return MembershipTOTPCodes{}, fmt.Errorf("未登录 JoyMaaS 或登录态已过期")
	}
	if accountID <= 0 {
		return MembershipTOTPCodes{}, fmt.Errorf("无效的会员账号 ID")
	}
	endpoint := strings.TrimRight(cfg.Endpoint, "/") + "/api/auth/membership/accounts/" + strconv.FormatInt(accountID, 10) + "/totp"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return MembershipTOTPCodes{}, err
	}
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: cfg.Token})

	resp, err := c.http.Do(req)
	if err != nil {
		return MembershipTOTPCodes{}, fmt.Errorf("获取 TOTP 验证码失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return MembershipTOTPCodes{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return MembershipTOTPCodes{}, fmt.Errorf("获取 TOTP 验证码返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out MembershipTOTPCodes
	if err := json.Unmarshal(body, &out); err != nil {
		return MembershipTOTPCodes{}, fmt.Errorf("解析 TOTP 响应失败: %w", err)
	}
	return out, nil
}
