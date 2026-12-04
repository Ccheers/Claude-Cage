package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

func TestSessionSyncHTTPConfigRoundTrip(t *testing.T) {
	profile := t.TempDir()
	s := &Server{profile: profile}

	putReq := httptest.NewRequest(http.MethodPut, "/api/session-sync", strings.NewReader(`{
		"enabled": true,
		"endpoint": "https://maas.example.com/",
		"ak": "ak-cage",
		"sk": "sk-super-secret",
		"user_id": 1001,
		"interval_seconds": 180
	}`))
	putReq.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	s.putSessionSync(rr, putReq)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "sk-super-secret") {
		t.Fatalf("response leaked SK: %s", rr.Body.String())
	}

	// Update interval without resending SK; existing SK must be preserved.
	putReq2 := httptest.NewRequest(http.MethodPut, "/api/session-sync", strings.NewReader(`{
		"enabled": true,
		"endpoint": "https://maas.example.com",
		"ak": "ak-cage",
		"sk": "",
		"user_id": 1001,
		"interval_seconds": 300
	}`))
	putReq2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	s.putSessionSync(rr2, putReq2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("second PUT status = %d, want 200 (body=%s)", rr2.Code, rr2.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/session-sync", nil)
	rr3 := httptest.NewRecorder()
	s.getSessionSync(rr3, getReq)
	if rr3.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rr3.Code)
	}
	var resp struct {
		Config sessionsync.PublicConfig `json:"config"`
	}
	if err := json.Unmarshal(rr3.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Config.Enabled || !resp.Config.HasSK || resp.Config.UserID != 1001 || resp.Config.IntervalSeconds != 300 {
		t.Fatalf("unexpected public config: %+v", resp.Config)
	}
	stored, err := sessionsync.LoadConfig(profile)
	if err != nil || stored.SK != "sk-super-secret" {
		t.Fatalf("stored SK = %q (err=%v), want sk-super-secret", stored.SK, err)
	}
}
