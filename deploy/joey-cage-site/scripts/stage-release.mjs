#!/usr/bin/env node
// Stages one Cage-Joey release into deploy/joey-cage-site/releases/ for the
// site image:
//
//   releases/releases.json        GitHub-compatible release list (one release)
//   releases/releases.json.sig    base64 ed25519 signature of releases.json
//   releases/v<version>/Cage-<version>-macos-arm64.dmg
//   releases/v<version>/Cage-<version>-windows-amd64-setup.exe
//
// The app's updater (internal/appupdate) only accepts releases.json with a
// valid signature, then downloads the asset for its platform and checks the
// SHA-256 recorded here. Asset names and URLs must match
// internal/appupdate/catalog (archiveName, releaseAssetBase).
//
//   node stage-release.mjs --version 0.2.5-joey.1 --mac Cage.dmg --windows setup.exe [--notes notes.md]
import { createHash, sign } from "node:crypto";
import { copyFileSync, createReadStream, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { loadPrivateKey } from "./release-key.mjs";

export const origin = "https://joey-cage.123u.com";
export const maxArchive = 2 * 1024 ** 3; // catalog.MaxArchive
const here = dirname(fileURLToPath(import.meta.url));

export function assetName(version, platform) {
  return platform === "mac" ? `Cage-${version}-macos-arm64.dmg` : `Cage-${version}-windows-amd64-setup.exe`;
}

export function validVersion(version) {
  return /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)-joey\.[1-9]\d*$/.test(version);
}

async function sha256(path) {
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  return hash.digest("hex");
}

export async function stageRelease({ version, mac, windows, notes = "", out = join(here, "..", "releases"), key = loadPrivateKey(), now = new Date() }) {
  if (!validVersion(version)) throw new Error(`version must look like 0.2.5-joey.1, got ${version}`);
  const inputs = Object.entries({ mac, windows }).filter(([, path]) => path);
  if (!inputs.length) throw new Error("give at least one of --mac or --windows");
  for (const [platform, path] of inputs) {
    const size = statSync(path).size;
    if (!(size > 0 && size <= maxArchive)) throw new Error(`${platform} archive ${path} must be 1 byte to 2 GiB`);
  }
  const tag = `v${version}`;
  // The image carries exactly one release: rollback means redeploying an
  // older image tag, never an older entry in the same manifest.
  rmSync(out, { recursive: true, force: true });
  mkdirSync(join(out, tag), { recursive: true });
  const assets = [];
  for (const [platform, path] of inputs) {
    const name = assetName(version, platform);
    const target = join(out, tag, name);
    copyFileSync(path, target);
    assets.push({
      name,
      browser_download_url: `${origin}/releases/${tag}/${name}`,
      size: statSync(target).size,
      digest: `sha256:${await sha256(target)}`,
      state: "uploaded",
    });
  }
  const manifest = Buffer.from(`${JSON.stringify([{
    tag_name: tag,
    name: `Cage-Joey ${version}`,
    draft: false,
    prerelease: false,
    published_at: now.toISOString(),
    body: notes,
    assets,
  }], null, 2)}\n`);
  writeFileSync(join(out, "releases.json"), manifest);
  writeFileSync(join(out, "releases.json.sig"), `${sign(null, manifest, key).toString("base64")}\n`);
  return { out, tag, assets };
}

async function main(argv) {
  const { values } = parseArgs({ args: argv, options: {
    version: { type: "string" }, mac: { type: "string" }, windows: { type: "string" },
    notes: { type: "string" }, out: { type: "string" },
  } });
  const result = await stageRelease({
    version: values.version,
    mac: values.mac && resolve(values.mac),
    windows: values.windows && resolve(values.windows),
    notes: values.notes ? readFileSync(values.notes, "utf8") : "",
    ...(values.out ? { out: resolve(values.out) } : {}),
  });
  console.log(`staged ${result.tag} in ${result.out}`);
  for (const asset of result.assets) console.log(`  ${asset.name}  ${asset.size} bytes  ${asset.digest}`);
  console.log(`  ${basename(result.out)}/releases.json(.sig) signed`);
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2)).catch((error) => { console.error(error.message); process.exitCode = 1; });
}
