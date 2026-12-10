package workbench

import (
	"context"
	"encoding/json"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

type joeyNetworkPreferences struct {
	AllowPrivateNetworks bool `json:"allow_private_networks"`
}

func defaultJoeyNetworkPreferences() joeyNetworkPreferences {
	return joeyNetworkPreferences{AllowPrivateNetworks: true}
}

func joeyTestPreferences(preferences Preferences) Preferences {
	preferences.joeyNetworkPreferences = defaultJoeyNetworkPreferences()
	return preferences
}

func applyJoeyNetworkRestoreDefault(preferences *Preferences, data []byte) {
	var previous struct {
		Preferences map[string]json.RawMessage `json:"preferences"`
	}
	if json.Unmarshal(data, &previous) != nil {
		return
	}
	if _, ok := previous.Preferences["allow_private_networks"]; !ok {
		preferences.AllowPrivateNetworks = true
	}
}

func applyJoeyNetworkPreferences(c *cage.Config, preferences Preferences) {
	c.AllowPrivateNetworks = preferences.AllowPrivateNetworks
}

func (s *Server) joeyNetworkManagementBoundary(ctx context.Context, cfg cage.Config, observation guestObservation, set func(string, cage.CheckState, string, string)) {
	proxy, err := managedproxy.Load(s.profile)
	if err != nil || !joeyNetworkManagementBoundaryVerified(cfg, observation, s.managementRequiresSession(ctx), proxy.Auth != "") {
		return
	}
	evidence := "用户已启用宿主机本地 IPv4 TCP 直连；未授权工作台请求返回 401；链路本地元数据地址不可达；宿主机代理入口要求 Cage 代理认证"
	set("management_boundary", cage.CheckPassed, evidence, "")
}

func joeyNetworkManagementBoundaryVerified(cfg cage.Config, observation guestObservation, managementRequiresSession, proxyAuthenticated bool) bool {
	return cfg.AllowPrivateNetworks && managementRequiresSession && proxyAuthenticated &&
		!observation.ManagementConnected &&
		observation.LinkLocalConnected != nil && !*observation.LinkLocalConnected &&
		observation.ProxyEndpointConnected != nil
}
