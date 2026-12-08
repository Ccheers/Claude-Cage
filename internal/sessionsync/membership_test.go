package sessionsync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenAPIClientMembershipEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("joymaas_token")
		if err != nil || cookie.Value != "jwt-abc" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/membership/accounts":
			if r.URL.Query().Get("include_proxy_credentials") != "1" {
				t.Errorf("expected include_proxy_credentials=1")
			}
			_ = json.NewEncoder(w).Encode(MembershipList{
				Version: "v-hash-1",
				List: []MembershipAccount{{
					ID:          11,
					Name:        "Claude-01",
					AccountType: "claude",
					LoginEmail:  "c01@example.com",
					Enabled:     true,
					HasPassword: true,
					Proxy: &MembershipProxy{
						ID:             3,
						Name:           "US-Socks",
						Scheme:         "socks5",
						Host:           "203.0.113.10",
						Port:           1080,
						URL:            "socks5://203.0.113.10:1080",
						HasCredentials: true,
						Username:       "u1",
						Password:       "p1",
					},
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/membership/accounts/11/password/reveal":
			_ = json.NewEncoder(w).Encode(map[string]string{"password": "my-password"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/membership/accounts/11/totp":
			_ = json.NewEncoder(w).Encode(MembershipTOTPCodes{
				ServerTime: 1700000000,
				Email:      &MembershipCode{Code: "123456", ExpiresAt: 1700000030, Period: 30},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewOpenAPIClient(srv.Client())
	cfg := Config{
		Endpoint:       srv.URL,
		Token:          "jwt-abc",
		TokenExpiresAt: time.Now().Add(24 * time.Hour),
		UserID:         42,
	}

	list, err := client.FetchMemberships(context.Background(), cfg, true)
	if err != nil {
		t.Fatalf("FetchMemberships: %v", err)
	}
	if list.Version != "v-hash-1" || len(list.List) != 1 || list.List[0].Proxy.Password != "p1" {
		t.Fatalf("unexpected membership list: %+v", list)
	}
	sanitized := list.List[0].Proxy.Sanitized()
	if sanitized.Password != "" || sanitized.Username != "" || !sanitized.HasCredentials {
		t.Fatalf("Sanitized should clear creds: %+v", sanitized)
	}

	pw, err := client.RevealMembershipPassword(context.Background(), cfg, 11)
	if err != nil || pw != "my-password" {
		t.Fatalf("RevealMembershipPassword: pw=%q err=%v", pw, err)
	}
	totp, err := client.FetchMembershipTOTP(context.Background(), cfg, 11)
	if err != nil || totp.Email == nil || totp.Email.Code != "123456" {
		t.Fatalf("FetchMembershipTOTP: %+v err=%v", totp, err)
	}
}
