package appupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The release machinery stays tested for the future Cage-Joey channel.
func TestMain(m *testing.M) {
	channelEnabled = true
	os.Exit(m.Run())
}

func TestDisabledChannelNeverChecksUpstream(t *testing.T) {
	channelEnabled = false
	t.Cleanup(func() { channelEnabled = true })
	// No network is reachable through this transport: any request would fail.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	config := filepath.Join(t.TempDir(), "config.json")

	for _, operation := range []string{"check", "download"} {
		var out bytes.Buffer
		if code := Run(config, []string{operation}, &out); code != 0 {
			t.Fatalf("%s exit = %d output=%s", operation, code, out.String())
		}
		var state State
		if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &state); err != nil {
			t.Fatalf("%s output: %v %s", operation, err, out.String())
		}
		if state.Phase != "current" || state.Message != ChannelDisabledMessage || state.LatestVersion != "" {
			t.Fatalf("%s state = %+v", operation, state)
		}
	}
	state, err := Check(context.Background(), config)
	if err != nil || state.Phase != "current" || state.Message != ChannelDisabledMessage {
		t.Fatalf("Check = %+v, %v", state, err)
	}
	about := CheckAbout(context.Background(), config)
	if about.Source.Status != "disabled" || about.Release.Status != "disabled" {
		t.Fatalf("CheckAbout = %+v", about)
	}
}
