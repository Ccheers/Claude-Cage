package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
	"github.com/Lee-xeo/Claude-Cage/internal/version"
)

type joeyCloudUpgradeNetwork struct {
	TargetVersion string  `json:"target_version"`
	PauseVersion  *uint64 `json:"pause_version"`
}

func JoeyCaptureCloudUpgradeNetwork(ctx context.Context, configPath string, out io.Writer) error {
	profile := filepath.Dir(configPath)
	intentPath := filepath.Join(profile, "network-intent.json")
	if err := host.CheckPrivateFile(intentPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := os.ReadFile(intentPath)
	if err != nil {
		return err
	}
	var intent networkIntent
	if err := json.Unmarshal(data, &intent); err != nil || intent.Version != 1 {
		return errors.New("无法确认升级前的联网状态")
	}
	if intent.Paused {
		return nil
	}
	environment, err := containerenv.Load(profile)
	if err != nil {
		return err
	}
	client, err := cage.OpenGateClient(environment.InstanceDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	state, err := client.Status(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	if state.Mode != cage.GateOpen || state.Fault || !state.PolicyVerified || !state.Until.After(now) ||
		state.Report == nil || state.Report.Authorizes(state.RunID, state.Configuration, now) != nil {
		return nil
	}
	return json.NewEncoder(out).Encode(joeyCloudUpgradeNetwork{TargetVersion: version.Version, PauseVersion: &intent.PauseVersion})
}

func (s *Server) startJoeyCloudUpgradeNetwork() {
	if !containerenv.Configured(s.profile) {
		return
	}
	path := filepath.Join(s.profile, "cloud-host", "upgrade-network.json")
	if err := host.CheckPrivateFile(path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			diagnostics.Log("warn", "cloud-upgrade", "自动联网检查记录不可用")
		}
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		diagnostics.Log("warn", "cloud-upgrade", "无法读取升级后的自动联网检查记录")
		return
	}
	if err := os.Remove(path); err != nil {
		diagnostics.Log("warn", "cloud-upgrade", "无法清理升级后的自动联网检查记录")
		return
	}
	var record joeyCloudUpgradeNetwork
	if json.Unmarshal(data, &record) != nil || record.TargetVersion != version.Version || record.PauseVersion == nil {
		return
	}
	wanted := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.closing && !s.networkPaused && s.safety.pauseVersion == *record.PauseVersion
	}
	if !wanted() {
		return
	}
	_, err = s.submitJob("network-recovery", func() error {
		if !wanted() {
			return context.Canceled
		}
		err := s.hookStartEnv(false)
		if !wanted() {
			return context.Canceled
		}
		return err
	})
	if err != nil {
		diagnostics.Log("warn", "cloud-upgrade", "无法提交升级后的自动联网检查")
	}
}
