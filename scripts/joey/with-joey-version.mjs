#!/usr/bin/env node
// Runs a build with the Cage-Joey version applied, then restores the upstream
// version files. Cage-Joey versions are `<upstream VERSION>-<suffix>`, e.g.
// 0.2.5-joey.1, with the suffix in scripts/joey/VERSION_SUFFIX, so the
// upstream VERSION and package.json files stay untouched in git.
//
//   node scripts/joey/with-joey-version.mjs --print        print the version
//   node scripts/joey/with-joey-version.mjs -- <command…>  run with it applied
//
// The command sees CAGE_JOEY_VERSION and CAGE_UPSTREAM_VERSION. Files are
// rewritten with upstream's own scripts/release-version.mjs (VERSION, the
// root, ui and www package.json and the lock files) and restored afterwards,
// also on Ctrl-C.
import { spawn } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { resolve } from "node:path";
import { versionFiles } from "../release-version.mjs";

const root = fileURLToPath(new URL("../../", import.meta.url));

export function joeyVersion() {
  const upstream = readFileSync(resolve(root, "VERSION"), "utf8").trim();
  const suffix = readFileSync(resolve(root, "scripts/joey/VERSION_SUFFIX"), "utf8").trim();
  if (!/^\d+\.\d+\.\d+$/.test(upstream)) {
    throw new Error(`VERSION is ${upstream}; expected a plain upstream release. If an interrupted build left it rewritten, run git checkout -- VERSION package.json ui/package.json ui/package-lock.json www/package.json www/package-lock.json`);
  }
  if (!/^joey\.[1-9]\d*$/.test(suffix)) throw new Error(`scripts/joey/VERSION_SUFFIX must look like joey.1, got ${suffix}`);
  return { upstream, version: `${upstream}-${suffix}` };
}

function main(args) {
  const { upstream, version } = joeyVersion();
  if (args[0] === "--print") { console.log(version); return; }
  if (args[0] !== "--" || args.length < 2) throw new Error("Usage: with-joey-version.mjs --print | -- <command…>");
  const rewritten = versionFiles(root, version);
  const originals = new Map([...rewritten.keys()].map((path) => [path, readFileSync(path, "utf8")]));
  let restored = false;
  const restore = () => {
    if (restored) return;
    restored = true;
    for (const [path, text] of originals) writeFileSync(path, text);
  };
  for (const [path, text] of rewritten) writeFileSync(path, text);
  console.error(`Cage-Joey version ${version} applied for this build`);
  const child = spawn(args[1], args.slice(2), { stdio: "inherit", env: { ...process.env, CAGE_JOEY_VERSION: version, CAGE_UPSTREAM_VERSION: upstream } });
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => child.kill(signal));
  child.on("error", (error) => { restore(); console.error(error.message); process.exit(1); });
  child.on("exit", (code, signal) => {
    restore();
    console.error(`Upstream version ${upstream} restored`);
    process.exit(code ?? (signal ? 1 : 0));
  });
}

try { main(process.argv.slice(2)); } catch (error) { console.error(error.message); process.exitCode = 1; }
