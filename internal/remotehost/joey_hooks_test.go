package remotehost

// Cage-Joey tests for joey_hooks.go. The SSH fixture lives in deploy_test.go.

import (
	"context"
	"strings"
	"testing"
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
