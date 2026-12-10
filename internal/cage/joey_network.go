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

type joeyNetworkEgress struct {
	privateDial func(context.Context, string, string) (net.Conn, error)
}

func (c *Config) loadJoeyNetworkConfig(dir string) {
	var preferences struct {
		AllowPrivateNetworks bool `json:"allow_private_networks"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "workbench.json"))
	if err == nil && len(data) <= 1<<20 && json.Unmarshal(data, &preferences) == nil {
		c.AllowPrivateNetworks = preferences.AllowPrivateNetworks
	}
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
			{Net: netip.MustParsePrefix("10.0.0.0/8")},
			{Net: netip.MustParsePrefix("172.16.0.0/12")},
			{Net: netip.MustParsePrefix("192.168.0.0/16")},
		}
	}
}

func (e *Egress) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if e.privateDial != nil && (network == "tcp" || network == "tcp4" || network == "tcp6") {
		if dst, err := netip.ParseAddrPort(address); err == nil && dst.Addr().Unmap().Is4() && dst.Addr().Unmap().IsPrivate() {
			return e.privateDial(ctx, network, address)
		}
	}
	return e.dialProxyContext(ctx, network, address)
}
