// Cage-Joey counterpart of ../interface-language.test.mjs for the fork-only
// catalogs in ./locales. The upstream test skips this directory.
import { readdirSync, readFileSync } from "node:fs";
import assert from "node:assert/strict";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const languages = JSON.parse(read("../../../internal/uilocale/languages.json")).slice(1);
const fork = (id) => JSON.parse(read(`./locales/${id}.json`));
const upstream = (id) => JSON.parse(read(`../locales/${id}.json`));

// Shown through a lookup table or returned by the Go backend, so they never
// appear as a tr("…") literal.
const indirectKeys = [
  "Cage-Joey 自有更新渠道尚未开通",
  "Cage-Joey 只发布安装包，不核对上游源码提交",
  "Cage-Joey 自有更新渠道尚未开通，暂不检查更新",
  "Cage-Joey 发布清单签名无效，已拒绝此次更新",
  "登录请求已超时，请重新登录",
  "已在浏览器中取消 JoyMaaS 登录",
  "JoyMaaS 登录校验失败，请重试",
];

test("every fork catalog has the same keys, placeholders and no untranslated Han text", () => {
  const reference = Object.keys(fork(languages[0].id)).sort();
  for (const { id } of languages) {
    const catalog = fork(id);
    assert.deepEqual(Object.keys(catalog).sort(), reference, `${id}: key set differs from ${languages[0].id}`);
    for (const [source, value] of Object.entries(catalog)) {
      const placeholders = (text) => (text.match(/\{\d+\}/g) ?? []).sort();
      assert.ok(value.trim(), `${id}: empty translation for "${source}"`);
      assert.deepEqual(placeholders(value), placeholders(source), `${id}: interpolation for "${source}"`);
      if (id !== "zh-TW") assert.doesNotMatch(value, /\p{Script=Han}/u, `${id}: untranslated Han text in "${source}"`);
    }
  }
});

test("fork catalogs do not repeat keys that the upstream catalogs already translate", () => {
  for (const { id } of languages) {
    const base = upstream(id);
    const duplicates = Object.keys(fork(id)).filter((key) => Object.hasOwn(base, key));
    assert.deepEqual(duplicates, [], `${id}: delete these keys from ui/src/joey/locales/${id}.json, upstream now has them`);
  }
});

test("the merged catalogs cover every text that the fork UI translates", () => {
  const sources = new Set(indirectKeys);
  const files = readdirSync(new URL(".", import.meta.url), { recursive: true })
    .filter((name) => /\.(jsx|js|mjs)$/.test(name) && !/\.test\.mjs$/.test(name));
  for (const name of files) {
    for (const [, literal] of read(`./${name}`).matchAll(/\b(?:tr|translate)\(("(?:[^"\\\n]|\\.)*")/g)) {
      sources.add(JSON.parse(literal));
    }
  }
  const missing = [];
  for (const { id } of languages) {
    const catalog = { ...fork(id), ...upstream(id) };
    for (const source of sources) {
      if (typeof catalog[source] !== "string" || !catalog[source].trim()) missing.push(`${id}: ${source}`);
    }
  }
  assert.deepEqual(missing, []);
});
