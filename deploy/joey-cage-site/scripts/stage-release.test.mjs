import assert from "node:assert/strict";
import { createHash, createPublicKey, generateKeyPairSync, verify } from "node:crypto";
import { mkdtempSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { publicKeyBase64 } from "./release-key.mjs";
import { stageRelease, validVersion } from "./stage-release.mjs";

const temp = () => mkdtempSync(join(tmpdir(), "joey-stage-"));

test("stages a signed GitHub-compatible manifest the Go updater can verify", async () => {
  const dir = temp();
  const mac = join(dir, "in.dmg"), win = join(dir, "in.exe");
  writeFileSync(mac, "mac-bytes");
  writeFileSync(win, "windows-bytes");
  const { privateKey } = generateKeyPairSync("ed25519");
  const out = join(dir, "releases");
  writeFileSync(join(dir, "stale"), "x");
  await stageRelease({ version: "0.2.5-joey.3", mac, windows: win, notes: "notes", out, key: privateKey, now: new Date("2026-12-08T00:00:00Z") });

  const manifest = readFileSync(join(out, "releases.json"));
  const [release, ...rest] = JSON.parse(manifest);
  assert.equal(rest.length, 0);
  assert.equal(release.tag_name, "v0.2.5-joey.3");
  assert.equal(release.draft, false);
  assert.deepEqual(release.assets.map((a) => a.name), ["Cage-0.2.5-joey.3-macos-arm64.dmg", "Cage-0.2.5-joey.3-windows-amd64-setup.exe"]);
  for (const asset of release.assets) {
    const bytes = readFileSync(join(out, "v0.2.5-joey.3", asset.name));
    assert.equal(asset.browser_download_url, `https://joey-cage.123u.com/releases/v0.2.5-joey.3/${asset.name}`);
    assert.equal(asset.size, bytes.length);
    assert.equal(asset.digest, `sha256:${createHash("sha256").update(bytes).digest("hex")}`);
    assert.equal(asset.state, "uploaded");
  }
  // Rebuild the key from the raw base64 form compiled into Go, so the encoding
  // the app uses is the one checked here.
  const raw = publicKeyBase64(privateKey);
  const publicKey = createPublicKey({ key: { kty: "OKP", crv: "Ed25519", x: Buffer.from(raw, "base64").toString("base64url") }, format: "jwk" });
  const signature = Buffer.from(readFileSync(join(out, "releases.json.sig"), "utf8").trim(), "base64");
  assert.equal(signature.length, 64);
  assert.ok(verify(null, manifest, publicKey, signature));
});

test("restaging replaces the previous release and rejects bad input", async () => {
  const dir = temp();
  const mac = join(dir, "in.dmg");
  writeFileSync(mac, "mac");
  const { privateKey: key } = generateKeyPairSync("ed25519");
  const out = join(dir, "releases");
  await stageRelease({ version: "0.2.5-joey.1", mac, out, key });
  await stageRelease({ version: "0.2.5-joey.2", mac, out, key });
  assert.ok(!existsSync(join(out, "v0.2.5-joey.1")));
  assert.deepEqual(JSON.parse(readFileSync(join(out, "releases.json"))).map((r) => r.tag_name), ["v0.2.5-joey.2"]);
  await assert.rejects(stageRelease({ version: "0.2.5", mac, out, key }), /0\.2\.5-joey\.1/);
  await assert.rejects(stageRelease({ version: "0.2.5-joey.4", out, key }), /--mac or --windows/);
  writeFileSync(join(dir, "empty.dmg"), "");
  await assert.rejects(stageRelease({ version: "0.2.5-joey.4", mac: join(dir, "empty.dmg"), out, key }), /1 byte to 2 GiB/);
});

test("only upstream-version-joey.N versions are accepted", () => {
  for (const ok of ["0.2.5-joey.1", "1.10.0-joey.12"]) assert.ok(validVersion(ok), ok);
  for (const bad of ["0.2.5", "0.2.5-joey.0", "0.2.5-joey", "0.2.5-alpha.1", "v0.2.5-joey.1", "0.2.5-joey.01"]) assert.ok(!validVersion(bad), bad);
});
