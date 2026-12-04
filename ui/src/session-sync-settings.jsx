import React, { useCallback, useEffect, useState } from "react";
import { api } from "./api";
import { useTranslation } from "./interface-language.mjs";

const emptyDraft = () => ({
  enabled: false,
  endpoint: "",
  ak: "",
  sk: "",
  has_sk: false,
  algorithm: "sha256",
  user_id: "",
  interval_seconds: 300,
  cooldown_seconds: 30,
});

export function SessionSyncSettings({ ready }) {
  const tr = useTranslation();
  const [draft, setDraft] = useState(emptyDraft);
  const [syncStatus, setSyncStatus] = useState(null);
  const [saving, setSaving] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    try {
      const data = await api("/session-sync");
      const cfg = data?.config || {};
      setDraft({
        enabled: Boolean(cfg.enabled),
        endpoint: cfg.endpoint || "",
        ak: cfg.ak || "",
        sk: "",
        has_sk: Boolean(cfg.has_sk),
        algorithm: cfg.algorithm || "sha256",
        user_id: cfg.user_id ? String(cfg.user_id) : "",
        interval_seconds: cfg.interval_seconds || 300,
        cooldown_seconds: cfg.cooldown_seconds ?? 30,
      });
      setSyncStatus(data?.status || null);
      setError("");
    } catch (e) {
      setError(e.message);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const update = (field, value) => setDraft((old) => ({ ...old, [field]: value }));

  async function save(event) {
    event.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    setNotice("");
    try {
      const data = await api(
        "/session-sync",
        {
          enabled: Boolean(draft.enabled),
          endpoint: draft.endpoint.trim(),
          ak: draft.ak.trim(),
          sk: draft.sk.trim(),
          algorithm: draft.algorithm || "sha256",
          user_id: Number(draft.user_id) || 0,
          interval_seconds: Number(draft.interval_seconds) || 300,
          cooldown_seconds: Number(draft.cooldown_seconds),
        },
        "PUT",
      );
      const cfg = data?.config || {};
      setDraft((old) => ({
        ...old,
        enabled: Boolean(cfg.enabled),
        endpoint: cfg.endpoint || "",
        ak: cfg.ak || "",
        sk: "",
        has_sk: Boolean(cfg.has_sk),
        user_id: cfg.user_id ? String(cfg.user_id) : "",
        interval_seconds: cfg.interval_seconds || 300,
        cooldown_seconds: cfg.cooldown_seconds ?? 30,
      }));
      setSyncStatus(data?.status || null);
      setNotice(tr("会话同步配置已保存。"));
    } catch (e) {
      setError(e.message);
    } finally {
      setSaving(false);
    }
  }

  async function runNow() {
    if (syncing) return;
    setSyncing(true);
    setError("");
    setNotice("");
    try {
      const data = await api("/session-sync/run", {});
      setSyncStatus(data?.status || null);
      const r = data?.result || {};
      setNotice(tr("本次扫描 {0} 个文件，上传 {1} 个，跳过 {2} 个。", r.scanned ?? 0, r.uploaded ?? 0, r.skipped ?? 0));
    } catch (e) {
      setError(e.message);
    } finally {
      setSyncing(false);
    }
  }

  return (
    <section className="settings-group" aria-label={tr("会话同步")}>
      <h3>{tr("会话同步")}</h3>
      <form className="settings-card" onSubmit={save}>
        <label className="settings-row settings-switch-row">
          <span className="settings-row-copy">
            <strong>{tr("启用定时同步")}</strong>
            <small>{tr("定期把客机中的 ~/.claude/projects 增量压缩上传到 JoyMaaS 对象存储（凭据仅保存在宿主机）。")}</small>
          </span>
          <input
            type="checkbox"
            checked={draft.enabled}
            disabled={saving}
            onChange={(event) => update("enabled", event.target.checked)}
          />
        </label>
        <label className="settings-row">
          <span className="settings-row-copy">
            <strong>{tr("JoyMaaS 地址")}</strong>
          </span>
          <span className="settings-row-control settings-row-control--wide">
            <input
              value={draft.endpoint}
              disabled={saving}
              onChange={(event) => update("endpoint", event.target.value)}
              placeholder="https://maas.example.com"
              autoComplete="off"
              spellCheck="false"
            />
          </span>
        </label>
        <label className="settings-row">
          <span className="settings-row-copy">
            <strong>{tr("JoyMaaS 用户 ID")}</strong>
          </span>
          <span className="settings-row-control settings-row-control--wide">
            <input
              type="number"
              min="1"
              value={draft.user_id}
              disabled={saving}
              onChange={(event) => update("user_id", event.target.value)}
              placeholder="1001"
            />
          </span>
        </label>
        <label className="settings-row">
          <span className="settings-row-copy">
            <strong>OpenAPI AK</strong>
          </span>
          <span className="settings-row-control settings-row-control--wide">
            <input
              value={draft.ak}
              disabled={saving}
              onChange={(event) => update("ak", event.target.value)}
              autoComplete="off"
              spellCheck="false"
            />
          </span>
        </label>
        <label className="settings-row">
          <span className="settings-row-copy">
            <strong>OpenAPI SK</strong>
          </span>
          <span className="settings-row-control settings-row-control--wide">
            <input
              type="password"
              value={draft.sk}
              disabled={saving}
              onChange={(event) => update("sk", event.target.value)}
              placeholder={draft.has_sk ? tr("已保存，留空保持不变") : ""}
              autoComplete="off"
            />
          </span>
        </label>
        <label className="settings-row">
          <span className="settings-row-copy">
            <strong>{tr("同步间隔（秒）")}</strong>
          </span>
          <span className="settings-row-control">
            <input
              type="number"
              min="30"
              max="86400"
              value={draft.interval_seconds}
              disabled={saving}
              onChange={(event) => update("interval_seconds", event.target.value)}
            />
          </span>
        </label>
        <div className="settings-row">
          <span className="settings-row-copy">
            {syncStatus?.last_success_at ? (
              <small>
                {tr(
                  "上次成功同步：{0}（累计上传 {1} 个文件）",
                  new Date(syncStatus.last_success_at).toLocaleString(),
                  syncStatus.total_uploaded_count ?? 0,
                )}
              </small>
            ) : (
              <small>{syncStatus?.last_error || ""}</small>
            )}
          </span>
          <span className="settings-row-inline">
            <button type="submit" className="quiet-button" disabled={saving || syncing}>
              {saving ? tr("正在保存…") : tr("保存")}
            </button>
            <button
              type="button"
              className="quiet-button"
              disabled={saving || syncing || !ready || !draft.endpoint || !draft.ak || (!draft.has_sk && !draft.sk) || !draft.user_id}
              onClick={runNow}
            >
              {syncing ? tr("正在同步…") : tr("立即同步")}
            </button>
          </span>
        </div>
      </form>
      {notice && <p className="field-help" role="status">{notice}</p>}
      {error && <p className="error-message" role="alert">{tr(error)}</p>}
    </section>
  );
}
