package remotehost

// Cage-Joey tests for joey_hooks.go. The SSH fixture lives in deploy_test.go.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestJoeyCloudInstallOverSSH(t *testing.T) {
	profile := HostProfile{Name: "linux-vps", Host: "127.0.0.1", User: "ubuntu", Platform: "linux", Auth: AuthConfig{Kind: "agent"}, Executable: "cage"}

	t.Run("configured build_https_proxy is forwarded to install command", func(t *testing.T) {
		dir := t.TempDir()
		amdBody := []byte("amd64-kit-with-proxy")
		amdDigest := writeFixtureKit(t, dir, "amd64", amdBody)
		proxy := "http://198.51.100.10:8889"
		withProxy := profile
		withProxy.BuildHTTPSProxy = proxy

		f := newDeploySSHFixture(t, "missing:amd64", 0)
		if _, err := cloudEntryWithPayloadDir(context.Background(), f.client, withProxy, true, func(string) {}, dir); err != nil {
			t.Fatalf("cloudEntryWithPayloadDir(proxy): %v", err)
		}
		_, installCmd := f.upload()
		wantSuffix := " '" + amdDigest + "' '" + proxy + "'"
		if !strings.HasSuffix(installCmd, wantSuffix) {
			t.Fatalf("install command = %q, want suffix %q", installCmd, wantSuffix)
		}
	})

	t.Run("install streams remote checkpoint markers from stderr", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtureKit(t, dir, "amd64", []byte("amd64-kit-progress"))
		f := newDeploySSHFixture(t, "missing:amd64", 0)
		f.installStderr = strings.Join([]string{
			"noise line ignored",
			"CAGE_STAGE:cloud_engine_download:0",
			"CAGE_STAGE:cloud_engine_download:50",
			"CAGE_STAGE:cloud_engine_download:100",
			"CAGE_STAGE:cloud_engine_start",
			"CAGE_STAGE:cloud_base_image",
			"CAGE_STAGE:cloud_build_base",
			"CAGE_STAGE:cloud_build_tools",
			"CAGE_STAGE:cloud_build_commit",
			"CAGE_STAGE:cloud_setup",
			"CAGE_STAGE:unknown_stage",
			"",
		}, "\n")
		var phases []string
		if _, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, true, func(p string) {
			phases = append(phases, p)
		}, dir); err != nil {
			t.Fatalf("cloudEntryWithPayloadDir: %v", err)
		}
		got := strings.Join(phases, ",")
		for _, want := range []string{
			"cloud_engine_download_0",
			"cloud_engine_download_50",
			"cloud_engine_download_100",
			"cloud_engine_start",
			"cloud_base_image",
			"cloud_build_base",
			"cloud_build_tools",
			"cloud_build_commit",
			"cloud_setup",
			"server_handshake",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("phases %q missing %q", got, want)
			}
		}
		if strings.Contains(got, "unknown_stage") {
			t.Errorf("phases %q unexpectedly included unknown_stage", got)
		}
	})
}

func TestStageProgressWriterHandlesChunksBoundsAndValidation(t *testing.T) {
	var got []string
	w := newStageProgressWriter(func(phase string) {
		got = append(got, phase)
	})
	chunks := []string{
		"CAGE_STAGE:cloud_engine_",
		"download:25\r\n",
		"CAGE_STAGE:cloud_engine_download:25\n", // duplicate ignored
		"CAGE_STAGE:cloud_engine_download:101\n",
		"CAGE_STAGE:cloud_engine_download:-1\n",
		"CAGE_STAGE:cloud_engine_start:10\n",
		strings.Repeat("x", stageProgressLineLimit+50) + "\n",
		"CAGE_STAGE:cloud_build_tools\n",
		"CAGE_STAGE:cloud_setup", // trailing line without newline
	}
	for _, chunk := range chunks {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	w.Flush()
	want := []string{"cloud_engine_download_25", "cloud_build_tools", "cloud_setup"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStoreBuildHTTPSProxyValidationAndPersistence(t *testing.T) {
	store := NewStore(t.TempDir())
	base := HostProfile{
		Name:     "linux-vps",
		Host:     "192.0.2.10",
		Port:     22,
		User:     "ubuntu",
		Platform: "linux",
		Auth:     AuthConfig{Kind: "agent"},
	}

	for _, valid := range []string{"http://198.51.100.10:8889", "  http://proxy.example.com:3128  "} {
		p := base
		p.BuildHTTPSProxy = valid
		saved, err := store.Upsert(p)
		if err != nil {
			t.Fatalf("Upsert(%q) failed: %v", valid, err)
		}
		want := strings.TrimSpace(valid)
		if saved.BuildHTTPSProxy != want {
			t.Fatalf("saved.BuildHTTPSProxy = %q, want %q", saved.BuildHTTPSProxy, want)
		}
		reloaded, err := store.Get(saved.ID)
		if err != nil {
			t.Fatalf("Get(%q): %v", saved.ID, err)
		}
		if reloaded.BuildHTTPSProxy != want {
			t.Fatalf("reloaded.BuildHTTPSProxy = %q, want %q", reloaded.BuildHTTPSProxy, want)
		}
	}

	for _, invalid := range []string{
		"https://proxy.example.com:3128",
		"http://user:pass@proxy.example.com:3128",
		"http://proxy.example.com:0",
		"http://proxy.example.com:65536",
		"http://proxy.example.com",
		"http://proxy.example.com:3128/path",
		"http://bad..host:3128",
	} {
		p := base
		p.BuildHTTPSProxy = invalid
		if _, err := store.Upsert(p); err == nil {
			t.Fatalf("Upsert(%q) succeeded, want validation error", invalid)
		}
	}

	win := base
	win.Platform = "windows"
	win.BuildHTTPSProxy = "http://198.51.100.10:8889"
	savedWin, err := store.Upsert(win)
	if err != nil {
		t.Fatalf("Upsert(windows): %v", err)
	}
	if savedWin.BuildHTTPSProxy != "" {
		t.Fatalf("windows BuildHTTPSProxy = %q, want empty", savedWin.BuildHTTPSProxy)
	}
}

func TestJoeyCloudUpgradeNeeded(t *testing.T) {
	cases := []struct {
		remote, local string
		want          bool
	}{
		{"0.2.5-joey.2", "0.2.5-joey.5", true},
		{"0.2.5-joey.9", "0.2.5-joey.10", true},
		{"0.2.4", "0.2.5-joey.1", true},
		{"0.2.5-joey.5", "0.2.5-joey.5", false},
		{"0.2.5-joey.6", "0.2.5-joey.5", false},
		{"0.2.6-joey.1", "0.2.5-joey.5", false},
		{"", "0.2.5-joey.5", false},
		{"0.2.5-joey.2", "", false},
	}
	for _, tc := range cases {
		if got := joeyCloudUpgradeNeeded(tc.remote, tc.local); got != tc.want {
			t.Errorf("joeyCloudUpgradeNeeded(%q, %q) = %v, want %v", tc.remote, tc.local, got, tc.want)
		}
	}
}

type upgradeSSHFixture struct {
	client             *ssh.Client
	mu                 sync.Mutex
	initialManifest    []byte
	upgradedManifest   []byte
	upgradeProbeOutput string
	upgradeProbeExit   uint32
	upgradeStderr      string
	upgradeExit        uint32
	upgraded           bool
	probeCalls         int
	upgradeCalls       int
	uploaded           []byte
	upgradeCmd         string
}

func newUpgradeSSHFixture(t *testing.T, initialVer, upgradedVer, upgradeProbeOut string) *upgradeSSHFixture {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	makeManifest := func(ver, ticket string) []byte {
		b, _ := json.Marshal(ServerManifest{
			APIProtocol: APIProtocol,
			InstanceID:  strings.Repeat("b", 64),
			Version:     ver,
			Platform:    "linux",
			Runtime:     "container",
			Origin:      "http://127.0.0.1:41234",
			Ticket:      ticket,
		})
		return b
	}
	f := &upgradeSSHFixture{
		initialManifest:    makeManifest(initialVer, strings.Repeat("1", 48)),
		upgradedManifest:   makeManifest(upgradedVer, strings.Repeat("2", 48)),
		upgradeProbeOutput: upgradeProbeOut,
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	serverCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil },
	}
	serverCfg.AddHostKey(hostSigner)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		sconn, chans, reqs, err := ssh.NewServerConn(conn, serverCfg)
		if err != nil {
			return
		}
		defer sconn.Close()
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			if ch.ChannelType() != "session" {
				ch.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			channel, requests, err := ch.Accept()
			if err != nil {
				return
			}
			go f.handleSession(channel, requests)
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "ubuntu",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(clientSigner)},
		HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	f.client = client
	return f
}

func (f *upgradeSSHFixture) handleSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	for req := range requests {
		if req.Type != "exec" {
			req.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		_ = ssh.Unmarshal(req.Payload, &payload)
		req.Reply(true, nil)
		var code uint32
		switch {
		case strings.Contains(payload.Command, "'cage-cloud' 'upgrade-probe'"):
			f.mu.Lock()
			f.probeCalls++
			out, exitCode := f.upgradeProbeOutput, f.upgradeProbeExit
			f.mu.Unlock()
			_, _ = io.WriteString(channel, out)
			code = exitCode
		case strings.Contains(payload.Command, "'cage-cloud' 'upgrade'"):
			data, _ := io.ReadAll(channel)
			f.mu.Lock()
			f.upgradeCalls++
			f.uploaded = data
			f.upgradeCmd = payload.Command
			stderr, exitCode := f.upgradeStderr, f.upgradeExit
			if exitCode == 0 {
				f.upgraded = true
			}
			f.mu.Unlock()
			if stderr != "" {
				_, _ = io.WriteString(channel.Stderr(), stderr)
			}
			code = exitCode
		case strings.Contains(payload.Command, "'cage-cloud' 'entry'"):
			f.mu.Lock()
			out := f.initialManifest
			if f.upgraded {
				out = f.upgradedManifest
			}
			f.mu.Unlock()
			_, _ = channel.Write(out)
		case strings.Contains(payload.Command, "server-entry --json"):
			f.mu.Lock()
			out := f.initialManifest
			if f.upgraded {
				out = f.upgradedManifest
			}
			f.mu.Unlock()
			_, _ = channel.Write(out)
		default:
			code = 2
		}
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
		return
	}
}

func TestJoeyCloudAutoUpgradeOverSSH(t *testing.T) {
	origVer := joeyLocalVersion
	origPoll := joeyUpgradeEntryPollInterval
	t.Cleanup(func() {
		joeyLocalVersion = origVer
		joeyUpgradeEntryPollInterval = origPoll
	})
	joeyLocalVersion = func() string { return "0.2.5-joey.5" }
	joeyUpgradeEntryPollInterval = 10 * time.Millisecond

	profile := HostProfile{Name: "linux-vps", Host: "127.0.0.1", User: "ubuntu", Platform: "linux", Auth: AuthConfig{Kind: "agent"}, Executable: "cage"}

	t.Run("upgrades older managed host and returns fresh manifest", func(t *testing.T) {
		dir := t.TempDir()
		kitBody := []byte("upgraded-amd64-kit-bytes")
		kitDigest := writeFixtureKit(t, dir, "amd64", kitBody)

		f := newUpgradeSSHFixture(t, "0.2.5-joey.2", "0.2.5-joey.5", "managed:amd64")
		f.upgradeStderr = strings.Join([]string{
			"CAGE_STAGE:cloud_upgrade_stop",
			"CAGE_STAGE:cloud_upgrade_install",
			"CAGE_STAGE:cloud_upgrade_start",
			"",
		}, "\n")
		var phases []string
		out, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, false, func(p string) {
			phases = append(phases, p)
		}, dir)
		if err != nil {
			t.Fatalf("cloudEntryWithPayloadDir: %v", err)
		}
		if !bytes.Equal(out, f.upgradedManifest) {
			t.Fatalf("manifest = %q, want upgraded %q", out, f.upgradedManifest)
		}
		if !bytes.Equal(f.uploaded, kitBody) {
			t.Fatalf("uploaded = %q, want %q", f.uploaded, kitBody)
		}
		if !strings.HasSuffix(f.upgradeCmd, " '"+kitDigest+"'") {
			t.Fatalf("upgrade command missing digest %s: %s", kitDigest, f.upgradeCmd)
		}
		joined := strings.Join(phases, ",")
		for _, want := range []string{"cloud_upgrade_upload_0", "cloud_upgrade_upload_100", "cloud_upgrade_stop", "cloud_upgrade_install", "cloud_upgrade_start", "server_handshake"} {
			if !strings.Contains(joined, want) {
				t.Errorf("phases %q missing %q", joined, want)
			}
		}
	})

	t.Run("skips upgrade with zero extra SSH calls when already up to date", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtureKit(t, dir, "amd64", []byte("kit"))
		f := newUpgradeSSHFixture(t, "0.2.5-joey.5", "0.2.5-joey.5", "managed:amd64")
		out, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, false, func(string) {}, dir)
		if err != nil {
			t.Fatalf("cloudEntryWithPayloadDir: %v", err)
		}
		if !bytes.Equal(out, f.initialManifest) {
			t.Fatalf("unexpected manifest change")
		}
		if f.probeCalls != 0 || f.upgradeCalls != 0 {
			t.Fatalf("expected 0 upgrade probes/calls, got probe=%d upgrade=%d", f.probeCalls, f.upgradeCalls)
		}
	})

	t.Run("skips silently when local kit is absent", func(t *testing.T) {
		f := newUpgradeSSHFixture(t, "0.2.5-joey.2", "0.2.5-joey.5", "managed:amd64")
		out, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, false, func(string) {}, t.TempDir())
		if err != nil {
			t.Fatalf("cloudEntryWithPayloadDir: %v", err)
		}
		if !bytes.Equal(out, f.initialManifest) || f.upgradeCalls != 0 {
			t.Fatalf("expected graceful skip without local kit, upgradeCalls=%d", f.upgradeCalls)
		}
	})

	t.Run("skips silently when host is not a managed install", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtureKit(t, dir, "amd64", []byte("kit"))
		f := newUpgradeSSHFixture(t, "0.2.5-joey.2", "0.2.5-joey.5", "")
		f.upgradeProbeExit = 80
		out, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, false, func(string) {}, dir)
		if err != nil {
			t.Fatalf("cloudEntryWithPayloadDir: %v", err)
		}
		if !bytes.Equal(out, f.initialManifest) || f.upgradeCalls != 0 {
			t.Fatalf("expected graceful skip for manual install, upgradeCalls=%d", f.upgradeCalls)
		}
	})

	t.Run("reports rollback error clearly when remote restart fails", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtureKit(t, dir, "amd64", []byte("bad-kit"))
		f := newUpgradeSSHFixture(t, "0.2.5-joey.2", "0.2.5-joey.5", "managed:amd64")
		f.upgradeExit = 79
		_, err := cloudEntryWithPayloadDir(context.Background(), f.client, profile, false, func(string) {}, dir)
		var structured *Error
		if !errors.As(err, &structured) || structured.Code != "cloud_upgrade_failed" || !strings.Contains(structured.Message, "回滚") {
			t.Fatalf("err = %#v, want cloud_upgrade_failed mentioning rollback", err)
		}
	})
}
