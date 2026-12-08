package appupdate

// Cage-Joey update channel. Upstream files keep one-line seams that call here:
//   - update.go: releasesURL is the Cage-Joey manifest; Check and Run start
//     with `if !channelEnabled`; allowedURL asks
//     joeyAllowedURL first; findRelease passes the manifest to
//     joeyVerifiedManifest before parsing it.
//   - about.go: CheckAbout's `if !channelEnabled` guard, and checkAbout takes
//     the source status from joeySourceCheck.
//
// Cage-Joey builds carry no Apple or Authenticode signature, so the native
// updaters (desktop/JoeyUpdates.swift, desktop/windows/JoeyUpdates.cs) trust
// an archive by its SHA-256 alone. That digest comes from releases.json, which
// is only accepted with a valid ed25519 signature from the release key below.

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/appupdate/catalog"
	"github.com/Lee-xeo/Claude-Cage/internal/version"
)

// joeyReleasePublicKey verifies releases.json.sig. Its private half lives on
// the packaging Mac (deploy/joey-cage-site/scripts/release-key.mjs).
const joeyReleasePublicKey = "nS6ktFKs8IC/36kWFP/VQgmBZADRU+GpshVFkAUxxlQ="

// joeyManifestKey is a variable so tests can sign with their own key.
var joeyManifestKey = mustJoeyPublicKey(joeyReleasePublicKey)

func mustJoeyPublicKey(encoded string) ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		panic("invalid Cage-Joey release public key")
	}
	return ed25519.PublicKey(raw)
}

// ChannelDisabledMessage explains why no update check ran.
const ChannelDisabledMessage = catalog.ChannelDisabledMessage

// channelEnabled gates every public entry point.
var channelEnabled = catalog.ChannelEnabled

func channelDisabledState() State {
	return State{CurrentVersion: version.Version, Phase: "current", Message: ChannelDisabledMessage}
}

func channelDisabledAbout() AboutCheck {
	disabled := CheckItem{Status: "disabled"}
	return AboutCheck{Build: version.CurrentBuild(), Source: disabled, Release: disabled, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
}

// joeyAllowedURL replaces upstream's GitHub allow list (decided is always
// true): only HTTPS on the Cage-Joey host under /releases/, and no redirect
// to anywhere else.
func joeyAllowedURL(u *url.URL) (allowed, decided bool) {
	if catalog.UpstreamChannel {
		return false, false
	}
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Port() != "" && u.Port() != "443") {
		return false, true
	}
	return u.Hostname() == catalog.JoeyHost && strings.HasPrefix(u.Path, "/releases/") && !strings.Contains(u.Path, "/../"), true
}

// joeyVerifiedManifest returns the manifest only if releases.json.sig holds a
// valid signature of exactly these bytes.
func joeyVerifiedManifest(ctx context.Context, client *http.Client, manifest []byte) ([]byte, error) {
	if catalog.UpstreamChannel {
		return manifest, nil
	}
	resp, err := request(ctx, client, releasesURL+".sig")
	if err != nil {
		return nil, err
	}
	encoded, err := limitedBody(resp, 1<<10)
	if err != nil {
		return nil, err
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(joeyManifestKey, manifest, signature) {
		return nil, errors.New("Cage-Joey 发布清单签名无效，已拒绝此次更新")
	}
	return manifest, nil
}

// joeySourceCheck: Cage-Joey publishes releases only; there is no public
// source branch to compare the build commit with.
func joeySourceCheck(ctx context.Context, client *http.Client, current string) CheckItem {
	if catalog.UpstreamChannel {
		return checkSource(ctx, client, current)
	}
	return CheckItem{Status: "disabled"}
}

// UseUpstreamChannelForTests points the updater back at upstream's GitHub
// channel so upstream tests (here and in internal/workbench) keep passing.
// Call it from TestMain only.
func UseUpstreamChannelForTests() {
	catalog.UpstreamChannel = true
	releasesURL = catalog.ReleasesURL
}
