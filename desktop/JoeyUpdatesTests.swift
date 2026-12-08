import Foundation

// Built by scripts/joey/test-joey-updates.sh with -DCAGE_JOEY.
@main
enum JoeyUpdatesTests {
    static func expect(_ condition: Bool, _ message: String) {
        if !condition { FileHandle.standardError.write(Data("FAIL: \(message)\n".utf8)); exit(1) }
    }
    static func throwsError(_ body: () throws -> Any?) -> Bool { (try? body()) == nil }

    static func main() throws {
        expect(JoeyUpdateChannel.enabled, "compiled without -DCAGE_JOEY")
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("joey-updates-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: root) }
        func app(_ name: String, identifier: String, executable: String = "Cage") throws -> URL {
            let bundle = root.appendingPathComponent(name)
            try FileManager.default.createDirectory(at: bundle.appendingPathComponent("Contents/Resources"), withIntermediateDirectories: true)
            let info: [String: Any] = ["CFBundleIdentifier": identifier, "CFBundleExecutable": executable, "CageVersion": "0.2.5-joey.2"]
            try PropertyListSerialization.data(fromPropertyList: info, format: .xml, options: 0).write(to: bundle.appendingPathComponent("Contents/Info.plist"))
            let tool = bundle.appendingPathComponent("Contents/Resources/cage")
            try Data("#!/bin/sh\n".utf8).write(to: tool)
            try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: tool.path)
            return bundle
        }
        let good = try app("Cage.app", identifier: cageUpdateBundleID)
        expect(try CageUpdateFiles.signingInfo(good, bundle: true, currentApp: true) == JoeyUpdateChannel.publisher, "own app publisher")
        expect(try CageUpdateFiles.signingInfo(good, bundle: true, expectedTeam: JoeyUpdateChannel.publisher) == JoeyUpdateChannel.publisher, "expected publisher")
        expect(try CageUpdateFiles.signingInfo(good.appendingPathComponent("Contents/Resources/cage"), bundle: false) == JoeyUpdateChannel.publisher, "nested executable")
        expect(throwsError { try CageUpdateFiles.signingInfo(good, bundle: true, expectedTeam: cageOfficialAppleTeamID) }, "upstream publisher must not match")
        expect(throwsError { try CageUpdateFiles.signingInfo(good.appendingPathComponent("Contents/Info.plist"), bundle: false) }, "non-executable component")
        expect(throwsError { try CageUpdateFiles.signingInfo(good.appendingPathComponent("Contents/Resources/missing"), bundle: false) }, "missing component")
        let foreign = try app("Other.app", identifier: "com.example.other")
        expect(throwsError { try CageUpdateFiles.signingInfo(foreign, bundle: true) }, "foreign bundle identifier")
        let renamed = try app("Renamed.app", identifier: cageUpdateBundleID, executable: "Other")
        expect(throwsError { try CageUpdateFiles.signingInfo(renamed, bundle: true) }, "foreign executable")
        let link = root.appendingPathComponent("Link.app")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: good)
        expect(throwsError { try CageUpdateFiles.signingInfo(link, bundle: true) }, "symbolic link bundle")
        print("PASS: Cage-Joey publisher identity, nested components and foreign bundles")
    }
}
