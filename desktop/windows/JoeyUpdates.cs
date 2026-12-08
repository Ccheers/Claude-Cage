namespace Cage.Windows;

// Cage-Joey unsigned update channel.
//
// Cage-Joey builds carry no Authenticode signature, so the publisher checks in
// Authenticode.cs can never pass. With CAGE_JOEY defined (Directory.Build.targets
// next to this file does so unless -p:CageJoeyUpdates=false), every file's
// publisher is the fixed Cage-Joey identity below and an installer is trusted
// by its SHA-256: `cage app-update` takes it from the release manifest after
// verifying the manifest's ed25519 signature (internal/appupdate/joey_channel.go),
// and UpdateInstaller hashes the archive again before running it.
//
// Seams in upstream files: Authenticode.Identity asks JoeyUpdateChannel.Identity
// first; MainWindow opens JoeyUpdateChannel.ReleasePage for "releases".
internal static class JoeyUpdateChannel
{
#if CAGE_JOEY
    public static readonly bool Enabled = true;
#else
    public static readonly bool Enabled = false;
#endif
    public const string PublisherKey = "CAGE-JOEY-UNSIGNED-RELEASE-CHANNEL";
    public const string PublisherOrganization = "Cage-Joey";
    public const string ReleasePage = "https://joey-cage.123u.com/#download";

    public static (string Key, string Organization)? Identity(string path)
    {
        if (!Enabled) return null;
        if (!File.Exists(path)) throw new IOException("Cage-Joey 应用组件缺失：" + Path.GetFileName(path));
        return (PublisherKey, PublisherOrganization);
    }
}
