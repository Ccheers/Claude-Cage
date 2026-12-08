package catalog

// Repository and ReleasesURL in catalog.go are the upstream Claude-Cage
// release channel. Cage-Joey must not install upstream releases over itself:
// ChannelEnabled keeps every update entry point (native updaters,
// `cage update`, About) off until the Cage-Joey channel exists.
//
// TODO(cage-joey): publish Cage-Joey builds through our own update channel
// (for example a JoyMaaS release manifest whose assets live in TOS), then:
//   - point ReleasesURL (and the About checks in appupdate/about.go) at it;
//   - extend appupdate.allowedURL / releaseDigest / request for its hosts,
//     keeping SHA-256 verification of every downloaded archive;
//   - sign builds with our own identity and update the bundle/publisher
//     checks in desktop/Updates.swift and desktop/windows/AppUpdater.cs;
//   - set ChannelEnabled = true.

// ChannelEnabled reports whether Cage-Joey's own update channel is live.
const ChannelEnabled = false

// ChannelDisabledMessage is shown wherever an update check would have run.
const ChannelDisabledMessage = "Cage-Joey 自有更新渠道尚未开通，暂不检查更新"
