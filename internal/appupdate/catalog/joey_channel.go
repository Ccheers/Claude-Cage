package catalog

// Cage-Joey update channel. Select in catalog.go takes the asset base from
// releaseAssetBase, and appupdate requests JoeyReleasesURL instead of
// ReleasesURL. The channel is served by deploy/joey-cage-site, which
// publishes a GitHub-compatible releases.json (signed, see
// appupdate/joey_channel.go) and the installers it lists.

// JoeyOrigin is the Cage-Joey landing page and update server.
const JoeyOrigin = "https://joey-cage.123u.com"

// JoeyHost is JoeyOrigin's host name.
const JoeyHost = "joey-cage.123u.com"

// JoeyReleasesURL lists the published Cage-Joey releases.
const JoeyReleasesURL = JoeyOrigin + "/releases/releases.json"

// ChannelEnabled reports whether the Cage-Joey update channel is live.
const ChannelEnabled = true

// ChannelDisabledMessage is shown wherever an update check would have run
// while ChannelEnabled is false.
const ChannelDisabledMessage = "Cage-Joey 自有更新渠道尚未开通，暂不检查更新"

// UpstreamChannel switches every seam back to upstream's GitHub channel. Only
// tests set it (appupdate.UseUpstreamChannelForTests), so the upstream test
// suite keeps covering the release machinery the fork shares.
var UpstreamChannel = false

// releaseAssetBase is where every asset of the release tag must live.
func releaseAssetBase(tag string) string {
	if UpstreamChannel {
		return "https://github.com/" + Repository + "/releases/download/" + tag + "/"
	}
	return JoeyOrigin + "/releases/" + tag + "/"
}
