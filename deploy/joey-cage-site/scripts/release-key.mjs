#!/usr/bin/env node
// Cage-Joey release signing key (ed25519). Clients only accept a
// releases.json whose detached signature verifies against the public key
// compiled into internal/appupdate/joey_channel.go.
//
//   node release-key.mjs keygen   create the private key (refuses to overwrite)
//   node release-key.mjs public   print the base64 public key for joey_channel.go
//
// The private key stays at CAGE_JOEY_RELEASE_KEY
// (default ~/.config/cage-joey/release-ed25519.pem, mode 0600). Back it up:
// if it is lost, installed clients can no longer verify updates and every
// user has to install a build with the new public key by hand.
import { generateKeyPairSync, createPrivateKey, createPublicKey } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { pathToFileURL } from "node:url";

export const defaultKeyPath = () =>
  process.env.CAGE_JOEY_RELEASE_KEY || join(homedir(), ".config", "cage-joey", "release-ed25519.pem");

export function loadPrivateKey(path = defaultKeyPath()) {
  const key = createPrivateKey(readFileSync(path));
  if (key.asymmetricKeyType !== "ed25519") throw new Error(`${path} is not an ed25519 private key`);
  return key;
}

// Raw 32-byte public key, standard base64, as Go's ed25519.PublicKey expects.
export function publicKeyBase64(privateKey) {
  const jwk = createPublicKey(privateKey).export({ format: "jwk" });
  return Buffer.from(jwk.x, "base64url").toString("base64");
}

function main([command]) {
  const path = defaultKeyPath();
  if (command === "keygen") {
    if (existsSync(path)) throw new Error(`${path} already exists; refusing to replace the release key`);
    const { privateKey } = generateKeyPairSync("ed25519");
    mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
    writeFileSync(path, privateKey.export({ format: "pem", type: "pkcs8" }), { mode: 0o600, flag: "wx" });
    console.log(`private key: ${path}`);
    console.log(`public key:  ${publicKeyBase64(privateKey)}`);
  } else if (command === "public") {
    console.log(publicKeyBase64(loadPrivateKey(path)));
  } else {
    throw new Error("Usage: node release-key.mjs <keygen|public>");
  }
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  try { main(process.argv.slice(2)); } catch (error) { console.error(error.message); process.exitCode = 1; }
}
