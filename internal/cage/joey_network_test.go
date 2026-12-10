package cage

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJoeyPrivateNetworksRequireOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		cfg := DefaultConfig()
		cfg.AllowPrivateNetworks = enabled
		egress, err := NewEgress(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range []string{"10.0.0.1:443", "10.255.255.254:22", "172.16.0.1:80", "172.31.255.254:5432", "192.168.0.1:80", "192.168.255.254:8080"} {
			dst := netip.MustParseAddrPort(address)
			if egress.Allows("tcp", dst) != enabled {
				t.Errorf("enabled=%v address=%s", enabled, address)
			}
			if egress.Allows("udp", dst) {
				t.Errorf("UDP allowed for %s", address)
			}
		}
		for _, address := range []string{"127.0.0.1:80", "169.254.169.254:80", "100.64.0.1:443", "[::1]:80", "[fd00::1]:443", "198.18.0.1:80"} {
			if egress.Allows("tcp", netip.MustParseAddrPort(address)) {
				t.Errorf("enabled=%v unexpected destination=%s", enabled, address)
			}
		}
		if !egress.Allows("tcp", netip.MustParseAddrPort("1.1.1.1:443")) {
			t.Fatal("public TCP rejected")
		}
	}
}

func TestJoeyPrivateNetworksUseGateAndDirectNetwork(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "private-direct")
	}()
	cfg := DefaultConfig()
	cfg.ProxyURL = upstream.URL
	cfg.AllowPrivateNetworks = true
	gate, err := NewEgressGate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close("test complete")
	var directCalls atomic.Int32
	gate.raw.privateDial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "10.20.30.40:8443" {
			t.Errorf("unexpected direct request %s %s", network, address)
		}
		directCalls.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, target.Addr().String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	address := "10.20.30.40:8443"
	if _, err := gate.DialContext(ctx, "tcp", address); err == nil || calls.Load() != 0 || directCalls.Load() != 0 {
		t.Fatal("closed gate forwarded private traffic")
	}
	fixtureGrant(t, gate)
	if !gate.Status().PolicyVerified {
		t.Fatal("private-network option invalidated the gate policy")
	}
	conn, err := gate.DialContext(ctx, "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	data, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil || string(data) != "private-direct" || calls.Load() != 0 || directCalls.Load() != 1 {
		t.Fatalf("direct response=%q proxy calls=%d direct calls=%d error=%v", data, calls.Load(), directCalls.Load(), err)
	}
	if _, err := gate.DialContext(ctx, "tcp", "1.1.1.1:443"); err == nil || calls.Load() != 1 || directCalls.Load() != 1 {
		t.Fatal("public destination did not use the proxy")
	}
	target.Close()
	if _, err := gate.DialContext(ctx, "tcp", address); err == nil || calls.Load() != 1 {
		t.Fatal("private connection failure fell back to the proxy")
	}
	gate.Close("paused")
	if gate.Allows("tcp", netip.MustParseAddrPort(address)) {
		t.Fatal("paused gate allowed private traffic")
	}
}

func TestJoeyPrivateNetworkDirectConnection(t *testing.T) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var address netip.Addr
	for _, candidate := range addresses {
		prefix, err := netip.ParsePrefix(candidate.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			address = prefix.Addr()
			break
		}
	}
	if !address.IsValid() {
		t.Skip("当前测试主机没有私网 IPv4 接口")
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(address.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "host-private-network")
	}()
	var proxyCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	cfg := DefaultConfig()
	cfg.ProxyURL = upstream.URL
	cfg.AllowPrivateNetworks = true
	gate, err := NewEgressGate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close("test complete")
	fixtureGrant(t, gate)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := gate.DialContext(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	data, err := io.ReadAll(conn)
	if err != nil || string(data) != "host-private-network" || proxyCalls.Load() != 0 {
		t.Fatalf("direct response=%q proxy calls=%d error=%v", data, proxyCalls.Load(), err)
	}
}

func TestJoeyPrivateNetworkPreferenceAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := DefaultConfig()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil || loaded.AllowPrivateNetworks {
		t.Fatalf("default preference=%v error=%v", loaded.AllowPrivateNetworks, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workbench.json"), []byte(`{"allow_private_networks":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	enabled, err := Load(path)
	if err != nil || !enabled.AllowPrivateNetworks {
		t.Fatalf("enabled preference=%v error=%v", enabled.AllowPrivateNetworks, err)
	}
	if enabled.Fingerprint() == loaded.Fingerprint() {
		t.Fatal("policy change reused the old fingerprint")
	}
	data, err = json.Marshal(enabled)
	if err != nil || strings.Contains(string(data), "allow_private_networks") {
		t.Fatalf("strict configuration contains fork preference: %s error=%v", data, err)
	}
	cfg.AllowPrivateNetworks = true
	if enabled.Fingerprint() != cfg.Fingerprint() {
		t.Fatal("loaded and proposed policies have different fingerprints")
	}
	if err := os.WriteFile(filepath.Join(dir, "workbench.json"), []byte(`{"allow_private_networks":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	disabled, err := Load(path)
	if err != nil || disabled.AllowPrivateNetworks || disabled.Fingerprint() != loaded.Fingerprint() {
		t.Fatal("disabling did not restore the original policy")
	}
}
