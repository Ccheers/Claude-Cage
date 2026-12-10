package cage

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/netguard"
)

type joeyNetworkConfig struct {
	AllowPrivateNetworks bool `json:"-"`
}

const defaultAllowPrivateNetworks = true

type joeyNetworkEgress struct {
	privateDial func(context.Context, string, string) (net.Conn, error)
}

func (c *Config) loadJoeyNetworkConfig(dir string) {
	var preferences struct {
		AllowPrivateNetworks bool `json:"allow_private_networks"`
	}
	preferences.AllowPrivateNetworks = defaultAllowPrivateNetworks
	data, err := os.ReadFile(filepath.Join(dir, "workbench.json"))
	if err == nil && len(data) <= 1<<20 {
		_ = json.Unmarshal(data, &preferences)
	}
	c.AllowPrivateNetworks = preferences.AllowPrivateNetworks
}

func (c Config) writeJoeyNetworkFingerprint(w io.Writer) {
	if c.AllowPrivateNetworks {
		_, _ = io.WriteString(w, "\nallow_private_networks=1")
	}
}

func (e *Egress) configureJoeyNetwork(c Config) {
	if c.AllowPrivateNetworks {
		e.privateDial = (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		e.public.Allow = []netguard.Rule{
			{Net: netip.MustParsePrefix("127.0.0.0/8")},
			{Net: netip.MustParsePrefix("10.0.0.0/8")},
			{Net: netip.MustParsePrefix("172.16.0.0/12")},
			{Net: netip.MustParsePrefix("192.168.0.0/16")},
		}
	}
}

func (g *EgressGate) joeyNetworkLoopbackPolicyVerified() bool {
	return g.raw.Allows("tcp", netip.MustParseAddrPort("127.0.0.1:17777")) == g.config.AllowPrivateNetworks
}

func (e *Egress) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if e.privateDial != nil && (network == "tcp" || network == "tcp4" || network == "tcp6") {
		if dst, err := netip.ParseAddrPort(address); err == nil && dst.Addr().Unmap().Is4() &&
			(dst.Addr().Unmap().IsPrivate() || dst.Addr().Unmap().IsLoopback()) {
			return e.privateDial(ctx, network, address)
		}
	}
	return e.dialProxyContext(ctx, network, address)
}
