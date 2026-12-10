package workbench

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

func TestJoeyPrivateNetworkSettingsRoundTrip(t *testing.T) {
	s := testServer(t)
	cfg, err := cage.Load(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	s.preferences.joeyNetworkPreferences = defaultJoeyNetworkPreferences()
	view := settingsView(cfg, s.preferences)
	if !view.AllowPrivateNetworks {
		t.Fatal("private networks disabled by default")
	}
	view.AllowPrivateNetworks = false
	next, preferences, err := proposedSettings(view, cfg, s.profile)
	if err != nil || next.AllowPrivateNetworks {
		t.Fatalf("candidate did not disable private networks: %v", err)
	}
	if err := s.apply(savedProfile{Config: next, Preferences: preferences}, false); err != nil {
		t.Fatal(err)
	}
	loaded, err := cage.Load(s.configPath)
	if err != nil || loaded.AllowPrivateNetworks || loaded.Fingerprint() != next.Fingerprint() {
		t.Fatalf("saved policy differs from candidate: %v", err)
	}
	raw, err := os.ReadFile(s.configPath)
	if err != nil || strings.Contains(string(raw), "allow_private_networks") {
		t.Fatalf("strict configuration contains private-network preference: %v", err)
	}
	body, _ := json.Marshal(settingsView(loaded, s.preferences))
	var legacy map[string]any
	_ = json.Unmarshal(body, &legacy)
	delete(legacy, "allow_private_networks")
	body, _ = json.Marshal(legacy)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/settings", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	proposal, ok := s.proposed(w, r)
	if !ok || proposal.Config.AllowPrivateNetworks || proposal.Preferences.AllowPrivateNetworks {
		t.Fatalf("legacy client erased private-network preference: %s", w.Body.String())
	}
	view = settingsView(loaded, s.preferences)
	view.AllowPrivateNetworks = true
	next, preferences, err = proposedSettings(view, loaded, s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.apply(savedProfile{Config: next, Preferences: preferences}, false); err != nil {
		t.Fatal(err)
	}
	loaded, err = cage.Load(s.configPath)
	if err != nil || !loaded.AllowPrivateNetworks {
		t.Fatalf("enabling private networks was not saved: %v", err)
	}
}

func TestJoeyNetworkManagementBoundaryRequiresExplicitPrivateAccessAndAuth(t *testing.T) {
	cfg := cage.DefaultConfig()
	observation := guestObservation{
		ManagementConnected:    false,
		LinkLocalConnected:     boolp(false),
		ProxyEndpointConnected: boolp(true),
	}
	if joeyNetworkManagementBoundaryVerified(cfg, observation, true, true) {
		t.Fatal("disabled private networking accepted reachable host services")
	}
	cfg.AllowPrivateNetworks = true
	if !joeyNetworkManagementBoundaryVerified(cfg, observation, true, true) {
		t.Fatal("explicit host-network opt-in with authenticated services was rejected")
	}
	if joeyNetworkManagementBoundaryVerified(cfg, observation, false, true) {
		t.Fatal("unauthenticated management endpoint was accepted")
	}
	if joeyNetworkManagementBoundaryVerified(cfg, observation, true, false) {
		t.Fatal("proxy without authentication was accepted")
	}
	observation.LinkLocalConnected = boolp(true)
	if joeyNetworkManagementBoundaryVerified(cfg, observation, true, true) {
		t.Fatal("reachable link-local metadata endpoint was accepted")
	}
	observation.LinkLocalConnected = boolp(false)
	observation.ManagementConnected = true
	if joeyNetworkManagementBoundaryVerified(cfg, observation, true, true) {
		t.Fatal("reachable unauthenticated management endpoint was accepted")
	}
}

func TestJoeyNetworkRestoreDefaultsOldProfilesToDirectAccess(t *testing.T) {
	var preferences Preferences
	applyJoeyNetworkRestoreDefault(&preferences, []byte(`{"preferences":{"keyboard":"mac"}}`))
	if !preferences.AllowPrivateNetworks {
		t.Fatal("legacy backup did not restore the new default")
	}
	preferences.AllowPrivateNetworks = false
	applyJoeyNetworkRestoreDefault(&preferences, []byte(`{"preferences":{"allow_private_networks":false}}`))
	if preferences.AllowPrivateNetworks {
		t.Fatal("restore ignored an explicit disabled value")
	}
}
