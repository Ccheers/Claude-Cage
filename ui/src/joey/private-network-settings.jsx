import React from "react";
import { useTranslation } from "../interface-language.mjs";

export { privateNetworkEnvironmentChanged } from "./private-network-settings.mjs";

export function PrivateNetworkSettings({ draft, update, busy }) {
  const tr = useTranslation();
  return (
    <div className="settings-card">
      <label className="settings-row settings-switch-row">
        <span className="settings-row-copy">
          <strong>{tr("允许直连内网")}</strong>
          <small>{tr("默认关闭。开启后，10/8、172.16/12、192.168/16 的 TCP 连接通过宿主机网络直连，连通性取决于宿主机网络。")}</small>
        </span>
        <input
          type="checkbox"
          checked={Boolean(draft.allow_private_networks)}
          onChange={(event) => update("allow_private_networks", event.target.checked)}
          disabled={busy}
        />
      </label>
    </div>
  );
}
