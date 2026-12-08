package workbench

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

func TestBuildJoyMaasMihomoYAMLAndDefaultSelection(t *testing.T) {
	accounts := []sessionsync.MembershipAccount{
		{
			ID:          1,
			Name:        "Gemini-01",
			AccountType: "gemini",
			Enabled:     true,
			Proxy: &sessionsync.MembershipProxy{
				ID: 10, Name: "JP-HTTP", Scheme: "https", Host: "198.51.100.1", Port: 8443,
				HasCredentials: true, Username: "u1", Password: "p1",
			},
		},
		{
			ID:          2,
			Name:        "Claude-01",
			AccountType: "claude",
			Enabled:     true,
			Proxy: &sessionsync.MembershipProxy{
				ID: 20, Name: "US-Socks", Scheme: "socks5", Host: "203.0.113.5", Port: 1080,
				HasCredentials: true, Username: "u2", Password: "p2",
			},
		},
		{
			ID:          3,
			Name:        "OpenAI-01",
			AccountType: "openai",
			Enabled:     true,
			// Shares proxy 20 with Claude-01 -> should be deduplicated.
			Proxy: &sessionsync.MembershipProxy{
				ID: 20, Name: "US-Socks", Scheme: "socks5", Host: "203.0.113.5", Port: 1080,
				HasCredentials: true, Username: "u2", Password: "p2",
			},
		},
	}

	built, err := buildJoyMaasMihomoYAML(accounts)
	if err != nil {
		t.Fatalf("buildJoyMaasMihomoYAML: %v", err)
	}
	if built.proxyCount != 2 {
		t.Fatalf("expected 2 deduplicated proxies, got %d", built.proxyCount)
	}
	if built.defaultProxyID != 20 {
		t.Fatalf("expected Claude account's proxy 20 as default, got %d", built.defaultProxyID)
	}
	// Must parse cleanly with Cage's managedproxy.Parse.
	nodes, err := managedproxy.Parse(built.yamlData, joyMaasProxySourceID)
	if err != nil {
		t.Fatalf("managedproxy.Parse failed: %v\nyaml:\n%s", err, string(built.yamlData))
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 parsed nodes, got %d", len(nodes))
	}
	if nodes[0].Type != "http" || nodes[0].Config["tls"] != true || nodes[1].Type != "socks5" {
		t.Fatalf("unexpected node configs: %+v", nodes)
	}
}

func TestJoyMaasMembershipSyncApplyManualRespectAndRevoke(t *testing.T) {
	// Stub proxy core hooks so applyProxy runs without spawning real mihomo.
	origValidate := validateProxyCore
	origStart := startProxyCore
	origStop := stopProxyCore
	origCorePath := proxyCorePath
	t.Cleanup(func() {
		validateProxyCore = origValidate
		startProxyCore = origStart
		stopProxyCore = origStop
		proxyCorePath = origCorePath
	})

	startCalls := 0
	stopCalls := 0
	validateProxyCore = func(context.Context, string, managedproxy.Store) error { return nil }
	startProxyCore = func(context.Context, string, managedproxy.Store) error { startCalls++; return nil }
	stopProxyCore = func(string) error { stopCalls++; return nil }
	proxyCorePath = func() (string, error) { return "/fake/mihomo", nil }

	var mu sync.Mutex
	currentResponse := sessionsync.MembershipList{
		Version: "v1",
		List: []sessionsync.MembershipAccount{
			{
				ID:          5,
				Name:        "Claude-Team",
				AccountType: "claude",
				LoginEmail:  "claude@co.com",
				Enabled:     true,
				HasPassword: true,
				Proxy: &sessionsync.MembershipProxy{
					ID: 1, Name: "US-1", Scheme: "socks5", Host: "203.0.113.10", Port: 1080,
					URL: "socks5://203.0.113.10:1080", HasCredentials: true, Username: "alice", Password: "secret",
				},
			},
		},
	}

	joymaas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		resp := currentResponse
		mu.Unlock()
		switch r.URL.Path {
		case "/api/auth/membership/accounts":
			_ = json.NewEncoder(w).Encode(resp)
		case "/api/auth/membership/accounts/5/password/reveal":
			_ = json.NewEncoder(w).Encode(map[string]string{"password": "claude-pw"})
		case "/api/auth/membership/accounts/5/totp":
			_ = json.NewEncoder(w).Encode(sessionsync.MembershipTOTPCodes{
				ServerTime: 1700000000,
				Email:      &sessionsync.MembershipCode{Code: "654321", ExpiresAt: 1700000030, Period: 30},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer joymaas.Close()

	s := testServer(t)
	profile := s.profile
	// Start from an unconfigured proxy store (testServer pre-seeds a manual source).
	emptyStore, _ := managedproxy.Load(profile)
	emptyStore.Sources = nil
	emptyStore.Selected = ""
	emptyStore.Revision = ""
	if err := emptyStore.Save(profile); err != nil {
		t.Fatal(err)
	}
	if _, err := sessionsync.SaveConfig(profile, sessionsync.Config{
		Enabled:        true,
		Endpoint:       joymaas.URL,
		Token:          "jwt-token",
		TokenExpiresAt: time.Now().Add(24 * time.Hour),
		UserID:         99,
	}); err != nil {
		t.Fatal(err)
	}
	s.joyMaasAuth.client = sessionsync.NewOpenAPIClient(joymaas.Client())

	// 1. Initial sync: unconfigured store -> imports JoyMaaS source and auto-applies default node.
	cache, err := s.syncJoyMaasMembershipOnce(context.Background(), false, true)
	if err != nil {
		t.Fatalf("first sync failed: %v", err)
	}
	if !cache.AppliedProxy || cache.DefaultNodeID == "" || startCalls != 1 {
		t.Fatalf("expected proxy auto-applied once, got cache=%+v startCalls=%d", cache, startCalls)
	}
	// Verify cache file on disk does NOT contain proxy password.
	rawCache, err := os.ReadFile(s.joyMaasMembershipCachePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawCache), "secret") {
		t.Fatalf("membership cache file must not persist proxy credentials: %s", string(rawCache))
	}
	// Verify GET /api/proxy and GET /api/joymaas/membership never expose proxy credentials to UI.
	wProxy := request(s, "GET", "/api/proxy", s.origin, "", true)
	if wProxy.Code != 200 || strings.Contains(wProxy.Body.String(), "secret") {
		t.Fatalf("GET /api/proxy failed or leaked secret: code=%d body=%s", wProxy.Code, wProxy.Body.String())
	}
	wMem := request(s, "GET", "/api/joymaas/membership", s.origin, "", true)
	if wMem.Code != 200 || strings.Contains(wMem.Body.String(), "secret") {
		t.Fatalf("GET /api/joymaas/membership failed or leaked secret: code=%d body=%s", wMem.Code, wMem.Body.String())
	}

	// 2. Idempotent sync with same version -> no redundant core restart.
	if _, err := s.syncJoyMaasMembershipOnce(context.Background(), false, false); err != nil {
		t.Fatalf("idempotent sync failed: %v", err)
	}
	if startCalls != 1 {
		t.Fatalf("expected no restart on unchanged version, startCalls=%d", startCalls)
	}

	// 3. Admin updates proxy -> since route is JoyMaaS-managed, auto-reloads new proxy.
	mu.Lock()
	currentResponse = sessionsync.MembershipList{
		Version: "v2",
		List: []sessionsync.MembershipAccount{
			{
				ID:          5,
				Name:        "Claude-Team",
				AccountType: "claude",
				LoginEmail:  "claude@co.com",
				Enabled:     true,
				Proxy: &sessionsync.MembershipProxy{
					ID: 2, Name: "SG-2", Scheme: "http", Host: "198.51.100.22", Port: 8080,
					URL: "http://198.51.100.22:8080",
				},
			},
		},
	}
	mu.Unlock()
	cache2, err := s.syncJoyMaasMembershipOnce(context.Background(), false, false)
	if err != nil {
		t.Fatalf("update sync failed: %v", err)
	}
	if !cache2.AppliedProxy || startCalls != 2 {
		t.Fatalf("expected smooth reload on proxy change, startCalls=%d cache=%+v", startCalls, cache2)
	}

	// 4. User switches to a manual proxy node -> subsequent JoyMaaS updates must NOT override manual selection.
	store, err := managedproxy.Load(profile)
	if err != nil {
		t.Fatal(err)
	}
	manualYAML := []byte("proxies:\n  - name: Manual-Exit\n    type: http\n    server: 198.51.100.99\n    port: 8888\n")
	if err := store.Import("Manual", "", manualYAML, "manual-src", 0, ""); err != nil {
		t.Fatal(err)
	}
	var manualNodeID string
	for _, src := range store.Sources {
		if src.ID == "manual-src" {
			manualNodeID = src.Nodes[0].ID
		}
	}
	store.Selected = manualNodeID
	if err := store.Save(profile); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	currentResponse.Version = "v3"
	mu.Unlock()
	cache3, err := s.syncJoyMaasMembershipOnce(context.Background(), false, false)
	if err != nil {
		t.Fatalf("sync while manual active failed: %v", err)
	}
	if cache3.AppliedProxy || startCalls != 2 {
		t.Fatalf("expected manual route untouched, startCalls=%d cache=%+v", startCalls, cache3)
	}
	storeAfter, _ := managedproxy.Load(profile)
	if storeAfter.Selected != manualNodeID {
		t.Fatalf("manual selection was overwritten: got %q want %q", storeAfter.Selected, manualNodeID)
	}

	// 5. Switch back to JoyMaaS node, then admin revokes all proxies -> clears managed route and stops core.
	src, _ := findJoyMaasSource(storeAfter)
	storeAfter.Selected = src.Nodes[0].ID
	_ = storeAfter.Save(profile)
	mu.Lock()
	currentResponse = sessionsync.MembershipList{Version: "v4-empty", List: []sessionsync.MembershipAccount{}}
	mu.Unlock()
	if _, err := s.syncJoyMaasMembershipOnce(context.Background(), false, true); err != nil {
		t.Fatalf("revoke sync failed: %v", err)
	}
	storeRevoked, _ := managedproxy.Load(profile)
	if _, idx := findJoyMaasSource(storeRevoked); idx >= 0 {
		t.Fatalf("expected joymaas source removed after revoke")
	}
	if storeRevoked.Selected != "" || stopCalls == 0 {
		t.Fatalf("expected managed route cleared and core stopped: selected=%q stopCalls=%d", storeRevoked.Selected, stopCalls)
	}

	// 6. On-demand password reveal & TOTP endpoints enforce Cache-Control: no-store.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/joymaas/membership/accounts/{id}/password/reveal", s.revealJoyMaasMembershipPassword)
	mux.HandleFunc("GET /api/joymaas/membership/accounts/{id}/totp", s.getJoyMaasMembershipTOTP)

	rrPw := httptest.NewRecorder()
	mux.ServeHTTP(rrPw, httptest.NewRequest(http.MethodPost, "/api/joymaas/membership/accounts/5/password/reveal", nil))
	if rrPw.Code != http.StatusOK || rrPw.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rrPw.Body.String(), "claude-pw") {
		t.Fatalf("unexpected password reveal response: code=%d cc=%q body=%s", rrPw.Code, rrPw.Header().Get("Cache-Control"), rrPw.Body.String())
	}

	rrTotp := httptest.NewRecorder()
	mux.ServeHTTP(rrTotp, httptest.NewRequest(http.MethodGet, "/api/joymaas/membership/accounts/5/totp", nil))
	if rrTotp.Code != http.StatusOK || rrTotp.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rrTotp.Body.String(), "654321") {
		t.Fatalf("unexpected totp response: code=%d cc=%q body=%s", rrTotp.Code, rrTotp.Header().Get("Cache-Control"), rrTotp.Body.String())
	}
}
