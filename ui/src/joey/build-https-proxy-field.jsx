// Cage-Joey "first deployment download proxy" field for ../remote-host-form.jsx.
// Only Linux hosts build a guest image; the controller drops the value for
// Windows hosts (remotehost.normalizeJoeyProfile), so it is hidden there.
import React from "react";
import { useTranslation } from "../interface-language.mjs";

export function BuildHTTPSProxyField({ form, update }) {
  const tr = useTranslation();
  if ((form.platform || "linux") !== "linux") return null;
  return (
    <label>
      {tr("首次部署下载代理（可选）")}
      <input
        value={form.build_https_proxy || ""}
        onChange={(event) => update("build_https_proxy", event.target.value)}
        placeholder="http://127.0.0.1:7890"
        autoComplete="off"
        spellCheck="false"
      />
      <small>
        {tr("仅用于首次云端部署下载工具，填写无凭据的 http://主机:端口。留空时沿用服务器配置，不影响工作台代理。")}
      </small>
    </label>
  );
}
