import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { privateNetworkEnvironmentChanged } from "./private-network-settings.mjs";

test("内网直连设置默认开启，仅实际变化需要重启", () => {
  for (const before of [undefined, false, true]) {
    for (const after of [undefined, false, true]) {
      assert.equal(
        privateNetworkEnvironmentChanged(
          { allow_private_networks: after },
          { allow_private_networks: before },
        ),
        Boolean(after) !== Boolean(before),
      );
    }
  }
  assert.equal(privateNetworkEnvironmentChanged({}, {}), false);
});

test("设置页通过 fork 接缝呈现开关并触发重启确认", () => {
  const settings = readFileSync(new URL("../settings.jsx", import.meta.url), "utf8");
  assert.match(settings, /\) \|\| privateNetworkEnvironmentChanged\(draft, current\);/);
  assert.match(settings, /<PrivateNetworkSettings draft=\{draft\} update=\{update\} busy=\{busy\} \/>\s*<details className="settings-disclosure-card">/);
  const component = readFileSync(new URL("./private-network-settings.jsx", import.meta.url), "utf8");
  assert.match(component, /checked=\{Boolean\(draft.allow_private_networks\)\}/);
  assert.match(component, /update\("allow_private_networks", event.target.checked\)/);
  assert.match(component, /disabled=\{busy\}/);
  assert.ok(component.includes('tr("允许直连内网")'));
  assert.ok(component.includes('tr("默认开启。127/8、10/8、172.16/12、192.168/16 的 TCP 连接通过宿主机网络直连，包括宿主机回环服务。关闭后阻断这些地址。")'));
  assert.doesNotMatch(component, /经所选代理|代理出口|允许经代理访问内网/);
});
