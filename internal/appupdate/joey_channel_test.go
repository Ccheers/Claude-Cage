package appupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/appupdate/catalog"
)

// The upstream tests in this package exercise the shared release machinery
// against upstream's GitHub channel. The Cage-Joey tests below switch to the
// Cage-Joey channel with useJoeyChannel.
func TestMain(m *testing.M) {
	channelEnabled = true
	UseUpstreamChannelForTests()
	os.Exit(m.Run())
}

func useJoeyChannel(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldKey, oldURL := joeyManifestKey, releasesURL
	catalog.UpstreamChannel, joeyManifestKey, releasesURL = false, public, catalog.JoeyReleasesURL
	t.Cleanup(func() { catalog.UpstreamChannel, joeyManifestKey, releasesURL = true, oldKey, oldURL })
	return private
}

func TestJoeyReleaseKeyIsValid(t *testing.T) {
	if len(mustJoeyPublicKey(joeyReleasePublicKey)) != ed25519.PublicKeySize {
		t.Fatal("bad release key")
	}
}

func TestJoeyChannelAllowsOnlyItsOwnReleaseURLs(t *testing.T) {
	useJoeyChannel(t)
	for _, raw := range []string{
		"https://joey-cage.123u.com/releases/releases.json",
		"https://joey-cage.123u.com/releases/releases.json.sig",
		"https://joey-cage.123u.com/releases/v0.2.5-joey.2/Cage-0.2.5-joey.2-macos-arm64.dmg",
	} {
		u, _ := url.Parse(raw)
		if !allowedURL(u, false) || !allowedURL(u, true) {
			t.Errorf("rejected %s", raw)
		}
	}
	for _, raw := range []string{
		"http://joey-cage.123u.com/releases/releases.json",
		"https://joey-cage.123u.com/index.html",
		"https://joey-cage.123u.com/releases/../index.html",
		"https://joey-cage.123u.com:8443/releases/releases.json",
		"https://joey-cage.123u.com/releases/releases.json?x=1",
		"https://user@joey-cage.123u.com/releases/releases.json",
		"https://joey-cage.123u.com.evil.example/releases/releases.json",
		"https://api.github.com/repos/" + repository + "/releases",
		"https://github.com/" + repository + "/releases/download/v0.2.5/Cage-0.2.5-macos-arm64.dmg",
		"https://release-assets.githubusercontent.com/a",
	} {
		u, _ := url.Parse(raw)
		if allowedURL(u, true) {
			t.Errorf("allowed %s", raw)
		}
	}
}

func joeyRelease(v string) release {
	name := "Cage-" + v + "-macos-arm64.dmg"
	return release{Tag: "v" + v, Assets: []asset{{Name: name, URL: catalog.JoeyOrigin + "/releases/v" + v + "/" + name, Size: 3, Digest: "sha256:" + strings.Repeat("a", 64), State: "uploaded"}}}
}

func TestJoeySelectsNewerJoeyBuildFromItsOwnOrigin(t *testing.T) {
	useJoeyChannel(t)
	releases := []release{joeyRelease("0.2.5-joey.1"), joeyRelease("0.2.5-joey.10"), joeyRelease("0.2.5-joey.9")}
	got, err := catalog.Select(releases, "0.2.5-joey.2", "darwin", "arm64")
	if err != nil || got == nil || got.Version != "0.2.5-joey.10" {
		t.Fatalf("Select = %+v, %v", got, err)
	}
	if got, err := catalog.Select(releases[:1], "0.2.5-joey.1", "darwin", "arm64"); err != nil || got != nil {
		t.Fatalf("same version offered: %+v, %v", got, err)
	}
	foreign := joeyRelease("0.2.5-joey.11")
	foreign.Assets[0].URL = "https://github.com/" + repository + "/releases/download/v0.2.5-joey.11/" + foreign.Assets[0].Name
	if got, _ := catalog.Select([]release{foreign}, "0.2.5-joey.2", "darwin", "arm64"); got != nil {
		t.Fatalf("asset outside the Cage-Joey origin accepted: %+v", got)
	}
}

// joeyServer answers the manifest and its signature in place of the network.
func joeyServer(t *testing.T, manifest []byte, signature string) *http.Client {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/releases.json":
			_, _ = w.Write(manifest)
		case "/releases/releases.json.sig":
			_, _ = io.WriteString(w, signature+"\n")
		default:
			http.NotFound(w, r)
		}
	})
	return updateHTTPClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		return recorder.Result(), nil
	}))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJoeyManifestMustCarryAValidSignature(t *testing.T) {
	key := useJoeyChannel(t)
	manifest, _ := json.Marshal([]release{joeyRelease("0.2.5-joey.3")})
	sign := func(b []byte) string { return base64.StdEncoding.EncodeToString(ed25519.Sign(key, b)) }

	got, err := findRelease(context.Background(), joeyServer(t, manifest, sign(manifest)), "0.2.5-joey.2")
	if err != nil || got == nil || got.Version != "0.2.5-joey.3" {
		t.Fatalf("signed manifest: %+v, %v", got, err)
	}
	tampered := bytes.Replace(manifest, []byte("joey.3"), []byte("joey.4"), 1)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	for name, client := range map[string]*http.Client{
		"tampered manifest": joeyServer(t, tampered, sign(manifest)),
		"other key":         joeyServer(t, manifest, base64.StdEncoding.EncodeToString(ed25519.Sign(other, manifest))),
		"garbage signature": joeyServer(t, manifest, "not-base64"),
	} {
		if got, err := findRelease(context.Background(), client, "0.2.5-joey.2"); err == nil || got != nil {
			t.Errorf("%s accepted: %+v", name, got)
		}
	}
}

func TestJoeyAboutHasNoUpstreamSourceCheck(t *testing.T) {
	useJoeyChannel(t)
	if item := joeySourceCheck(context.Background(), nil, strings.Repeat("a", 40)); item.Status != "disabled" {
		t.Fatalf("source = %+v", item)
	}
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
