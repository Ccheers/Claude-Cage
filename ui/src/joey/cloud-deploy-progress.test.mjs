import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import test from "node:test";
import {
  CLOUD_DEPLOY_STEPS,
  CLOUD_UPGRADE_STEPS,
  CLOUD_DEPLOY_TRANSLATION_KEYS,
  cloudDeployProgress,
  cloudPhaseLabel,
  isCloudDeployPhase,
  isCloudUpgradePhase,
} from "./cloud-deploy-progress.mjs";
import { formatMessage } from "../message-catalog.mjs";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

test("cloudDeployProgress ignores non-deployment connection phases", () => {
  for (const phase of ["", "ssh_connect", "cloud_detect", "cloud_start", "server_handshake"]) {
    assert.equal(cloudDeployProgress(phase), null, phase);
    assert.equal(isCloudDeployPhase(phase), false, phase);
    assert.equal(isCloudUpgradePhase(phase), false, phase);
  }
});

test("cloudDeployProgress advances monotonically across cloud upgrade checkpoints", () => {
  const sequence = [
    "cloud_upgrade_upload_0",
    "cloud_upgrade_upload_50",
    "cloud_upgrade_upload_100",
    "cloud_upgrade_stop",
    "cloud_upgrade_install",
    "cloud_upgrade_start",
    "server_handshake",
  ];
  let previous = -1;
  for (const phase of sequence) {
    const progress = cloudDeployProgress(phase, { activeUpgrade: true });
    assert.ok(progress, `expected upgrade progress for ${phase}`);
    assert.equal(progress.mode, "upgrade");
    assert.ok(
      progress.percent >= previous,
      `${phase} percent ${progress.percent} regressed below ${previous}`,
    );
    assert.equal(progress.steps.length, CLOUD_UPGRADE_STEPS.length);
    previous = progress.percent;
  }
});

test("cloudDeployProgress advances monotonically across all checkpoints", () => {
  const sequence = [
    "cloud_upload_0",
    "cloud_upload_50",
    "cloud_install",
    "cloud_engine_download_0",
    "cloud_engine_download_50",
    "cloud_engine_download_100",
    "cloud_engine_start",
    "cloud_base_image",
    "cloud_build_base",
    "cloud_build_tools",
    "cloud_build_commit",
    "cloud_setup",
    "server_handshake",
  ];
  let previous = -1;
  for (const phase of sequence) {
    const progress = cloudDeployProgress(phase, { activeDeploy: true });
    assert.ok(progress, `expected progress for ${phase}`);
    assert.ok(
      progress.percent >= previous,
      `${phase} percent ${progress.percent} regressed below ${previous}`,
    );
    assert.equal(progress.steps.length, CLOUD_DEPLOY_STEPS.length);
    previous = progress.percent;
  }
  const handshake = cloudDeployProgress("server_handshake", { activeDeploy: true });
  assert.equal(handshake.currentId, "setup");
  assert.ok(handshake.percent >= 95 && handshake.percent < 100);
});

test("cloudDeployProgress marks earlier checkpoints done and active checkpoint failed on error", () => {
  const progress = cloudDeployProgress("cloud_build_tools", { failed: true });
  assert.equal(progress.failed, true);
  assert.equal(progress.currentId, "build_tools");
  assert.deepEqual(
    progress.steps.map((s) => [s.id, s.status]),
    [
      ["upload", "done"],
      ["engine_download", "done"],
      ["engine_start", "done"],
      ["base_image", "done"],
      ["build_base", "done"],
      ["build_tools", "failed"],
      ["build_commit", "pending"],
      ["setup", "pending"],
    ],
  );
});

test("cloudPhaseLabel and all cloud deploy checkpoint strings are localized across all 14 non-zh-CN locales", () => {
  const languages = JSON.parse(read("../../../internal/uilocale/languages.json")).slice(1);
  for (const { id } of languages) {
    // Fork strings live in ./locales and are merged over the upstream catalog.
    const catalog = { ...JSON.parse(read(`../locales/${id}.json`)), ...JSON.parse(read(`./locales/${id}.json`)) };
    const localize = (source, ...values) =>
      formatMessage(Object.hasOwn(catalog, source) ? catalog[source] : source, ...values);

    for (const key of CLOUD_DEPLOY_TRANSLATION_KEYS) {
      const translated = catalog[key] ?? "";
      assert.ok(translated.trim(), `${id}: missing cloud deploy key "${key}"`);
      if (id !== "zh-TW") {
        assert.doesNotMatch(translated, /\p{Script=Han}/u, `${id}: Han leak in "${key}" => "${translated}"`);
      }
    }

    for (const phase of [
      "cloud_upload_42",
      "cloud_engine_download_75",
      "cloud_engine_download",
      "cloud_engine_start",
      "cloud_base_image",
      "cloud_build_base",
      "cloud_build_tools",
      "cloud_build_commit",
      "cloud_setup",
      "cloud_install",
      "cloud_detect",
      "cloud_start",
      "cloud_upgrade_upload_42",
      "cloud_upgrade_stop",
      "cloud_upgrade_install",
      "cloud_upgrade_start",
    ]) {
      const label = cloudPhaseLabel(phase, localize);
      assert.ok(label.trim(), `${id}: empty label for ${phase}`);
      if (id !== "zh-TW") {
        assert.doesNotMatch(label, /\p{Script=Han}/u, `${id}: Han leak for ${phase} => "${label}"`);
      }
    }
  }
});
