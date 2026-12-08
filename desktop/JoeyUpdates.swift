import Foundation

/// Cage-Joey unsigned update channel.
///
/// Cage-Joey builds are ad-hoc signed, so the Apple Developer ID checks in
/// Updates.swift can never pass. When this file is compiled with
/// `-D CAGE_JOEY` (scripts/build-app.sh does so by default), the publisher
/// becomes the fixed Cage-Joey identity below and an archive is trusted by:
///   - its SHA-256, which `cage app-update` takes from the release manifest
///     after verifying the manifest's ed25519 signature
///     (internal/appupdate/joey_channel.go), and which `extract` checks again
///     before mounting the image;
///   - the bundle identity, version and architecture checks in verifyApp.
/// Without the flag (upstream tests) nothing changes.
///
/// Seams in upstream files: CageUpdateFiles.signingInfo asks
/// `JoeyUpdateChannel.signingInfo` first, verifyApp skips Gatekeeper
/// assessment when `JoeyUpdateChannel.enabled`, extract mounts
/// `JoeyUpdateChannel.imageAppName`, and Cage.swift opens
/// `JoeyUpdateChannel.releasePage` for the "releases" reference.
enum JoeyUpdateChannel {
    #if CAGE_JOEY
    static let enabled = true
    #else
    static let enabled = false
    #endif

    /// Stands in for an Apple Team ID (same shape, never issued by Apple).
    static let publisher = "CAGEJOEY01"
    static let releasePage = URL(string: "https://joey-cage.123u.com/#download")!
    /// The app inside the release dmg. Users drag it to /Applications on first
    /// install, so it keeps the Cage-Joey name next to upstream's Cage.app.
    static let imageAppName = enabled ? "Cage-Joey.app" : "Cage.app"

    /// Returns the Cage-Joey publisher for a Cage-Joey app or one of its
    /// executables, nil when the channel is off (upstream checks then run).
    static func signingInfo(_ url: URL, bundle: Bool, expectedTeam: String?) throws -> String? {
        guard enabled else { return nil }
        if let expectedTeam, expectedTeam != publisher { throw CageUpdateError("更新应用的发布者不匹配") }
        let values = try url.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey, .isRegularFileKey])
        guard values.isSymbolicLink != true else { throw CageUpdateError("更新应用包含符号链接入口") }
        if bundle {
            let plist = url.appendingPathComponent("Contents/Info.plist")
            guard values.isDirectory == true,
                  let info = try PropertyListSerialization.propertyList(from: Data(contentsOf: plist), format: nil) as? [String: Any],
                  info["CFBundleIdentifier"] as? String == cageUpdateBundleID,
                  info["CFBundleExecutable"] as? String == "Cage" else { throw CageUpdateError("Cage-Joey 应用身份不匹配") }
        } else {
            guard values.isRegularFile == true, FileManager.default.isExecutableFile(atPath: url.path) else {
                throw CageUpdateError("Cage-Joey 应用组件缺失或不可执行")
            }
        }
        return publisher
    }
}
