import React, { useEffect, useState } from "react";
import { Check, Copy, Eye, EyeOff, KeyRound, RefreshCw, ShieldCheck } from "lucide-react";
import { api, writeClipboard } from "../api";
import { useTranslation } from "../interface-language.mjs";
import "./joymaas-membership.css";

const TYPE_LABELS = {
  claude: "Claude",
  openai: "OpenAI",
  gemini: "Gemini",
};

function formatSyncTime(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  } catch {
    return "";
  }
}

export function JoyMaasProxySyncBanner({ onSynced, busy = false }) {
  const tr = useTranslation();
  const [data, setData] = useState(null);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");

  const load = async () => {
    try {
      const res = await api("/joymaas/membership");
      setData(res);
      setError("");
    } catch {
      // Ignore if endpoint is not available (e.g. legacy host).
    }
  };

  useEffect(() => {
    void load();
  }, []);

  if (!data || !data.authenticated) return null;

  const handleSync = async () => {
    if (syncing || busy) return;
    setSyncing(true);
    setError("");
    try {
      const res = await api("/joymaas/membership/sync", {});
      setData(res);
      await onSynced?.();
    } catch (e) {
      setError(e.message || tr("同步 JoyMaaS 代理失败"));
    } finally {
      setSyncing(false);
    }
  };

  const count = data.proxy_count ?? 0;
  const syncedLabel = formatSyncTime(data.synced_at);
  const errMsg = error || data.last_error;

  return (
    <section className="joymaas-proxy-banner" aria-label={tr("JoyMaaS 托管代理")}>
      <div className="joymaas-proxy-banner-icon" aria-hidden="true">
        <ShieldCheck size={18} />
      </div>
      <div className="joymaas-proxy-banner-copy">
        <strong>{tr("JoyMaaS 自动托管代理")}</strong>
        <span>
          {count > 0
            ? tr("已同步 {0} 个分配代理节点", count)
            : tr("当前未分配托管代理（可联系管理员或继续手动配置）")}
          {syncedLabel ? ` · ${tr("上次同步 {0}", syncedLabel)}` : ""}
        </span>
        {errMsg && <small className="joymaas-inline-error" role="alert">{errMsg}</small>}
      </div>
      <button
        type="button"
        className="quiet-button joymaas-sync-btn"
        disabled={syncing || busy}
        onClick={handleSync}
      >
        <RefreshCw size={14} className={syncing ? "spin" : ""} aria-hidden="true" />
        {syncing ? tr("同步中…") : tr("立即同步")}
      </button>
    </section>
  );
}

export function JoyMaasMembershipAccounts() {
  const tr = useTranslation();
  const [data, setData] = useState(null);
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");
  const [copiedKey, setCopiedKey] = useState("");
  const [passwords, setPasswords] = useState({});
  const [pwBusy, setPwBusy] = useState({});
  const [totps, setTotps] = useState({});
  const [totpBusy, setTotpBusy] = useState({});
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));

  const load = async () => {
    setLoading(true);
    try {
      const res = await api("/joymaas/membership");
      setData(res);
      setError("");
    } catch (e) {
      setError(e.message || tr("加载会员账号失败"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    const timer = setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 1000);
    return () => clearInterval(timer);
  }, []);

  const handleSync = async () => {
    if (syncing) return;
    setSyncing(true);
    setError("");
    try {
      const res = await api("/joymaas/membership/sync", {});
      setData(res);
    } catch (e) {
      setError(e.message || tr("同步失败"));
    } finally {
      setSyncing(false);
    }
  };

  const copyValue = async (key, value) => {
    if (!value) return;
    try {
      await writeClipboard(value);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? "" : cur)), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  const togglePassword = async (id) => {
    if (passwords[id] !== undefined) {
      setPasswords((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      return;
    }
    setPwBusy((prev) => ({ ...prev, [id]: true }));
    setError("");
    try {
      const res = await api(`/joymaas/membership/accounts/${id}/password/reveal`, {});
      setPasswords((prev) => ({ ...prev, [id]: res.password ?? "" }));
    } catch (e) {
      setError(e.message || tr("获取密码失败"));
    } finally {
      setPwBusy((prev) => ({ ...prev, [id]: false }));
    }
  };

  const fetchTOTP = async (id) => {
    setTotpBusy((prev) => ({ ...prev, [id]: true }));
    setError("");
    try {
      const res = await api(`/joymaas/membership/accounts/${id}/totp`);
      setTotps((prev) => ({ ...prev, [id]: res }));
      setNowSec(Math.floor(Date.now() / 1000));
    } catch (e) {
      setError(e.message || tr("获取验证码失败"));
    } finally {
      setTotpBusy((prev) => ({ ...prev, [id]: false }));
    }
  };

  if (!loading && (!data || !data.authenticated)) return null;

  const accounts = data?.accounts ?? [];
  const errMsg = error || data?.last_error;

  return (
    <section className="joymaas-membership-section" aria-label={tr("JoyMaaS 会员账号")}>
      <div className="joymaas-membership-header">
        <div>
          <h4>{tr("JoyMaaS 分配的会员账号")}</h4>
          <p>{tr("按需查看登录邮箱、密码与实时 TOTP 验证码；关联代理会自动同步至网络设置。")}</p>
        </div>
        <button
          type="button"
          className="quiet-button joymaas-sync-btn"
          disabled={syncing || loading}
          onClick={handleSync}
        >
          <RefreshCw size={14} className={syncing ? "spin" : ""} aria-hidden="true" />
          {syncing ? tr("同步中…") : tr("同步账号")}
        </button>
      </div>

      {errMsg && <p className="account-inline-error" role="alert">{errMsg}</p>}

      {loading && accounts.length === 0 ? (
        <div className="joymaas-membership-empty">{tr("正在加载会员账号…")}</div>
      ) : accounts.length === 0 ? (
        <div className="joymaas-membership-empty">{tr("当前暂无分配的会员账号。")}</div>
      ) : (
        <div className="joymaas-membership-grid">
          {accounts.map((acc) => {
            const pw = passwords[acc.id];
            const codes = totps[acc.id];
            const typeLabel = TYPE_LABELS[acc.account_type] || acc.account_type;
            return (
              <div key={acc.id} className="joymaas-membership-card">
                <div className="joymaas-membership-card-head">
                  <div className="joymaas-membership-title">
                    <span className={`joymaas-type-tag joymaas-type-${acc.account_type}`}>
                      {typeLabel}
                    </span>
                    <strong>{acc.name}</strong>
                  </div>
                  {acc.subscription_expires_on && (
                    <span className="joymaas-expiry">{tr("到期：{0}", acc.subscription_expires_on)}</span>
                  )}
                </div>

                {acc.plan_note && <div className="joymaas-plan-note">{acc.plan_note}</div>}

                <div className="joymaas-membership-rows">
                  <div className="joymaas-membership-row">
                    <span className="joymaas-row-label">{tr("登录邮箱")}</span>
                    <div className="joymaas-row-value">
                      <code>{acc.login_email || tr("未填写")}</code>
                      {acc.login_email && (
                        <button
                          type="button"
                          className="icon-button"
                          title={tr("复制邮箱")}
                          onClick={() => copyValue(`email-${acc.id}`, acc.login_email)}
                        >
                          {copiedKey === `email-${acc.id}` ? <Check size={14} /> : <Copy size={14} />}
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="joymaas-membership-row">
                    <span className="joymaas-row-label">{tr("关联代理")}</span>
                    <div className="joymaas-row-value">
                      <code>{acc.proxy ? `${acc.proxy.name} (${acc.proxy.url})` : tr("直连")}</code>
                    </div>
                  </div>

                  {acc.has_password && (
                    <div className="joymaas-membership-row">
                      <span className="joymaas-row-label">{tr("登录密码")}</span>
                      <div className="joymaas-row-value">
                        {pw !== undefined && (
                          <>
                            <code className="joymaas-secret-value">{pw || tr("（空）")}</code>
                            <button
                              type="button"
                              className="icon-button"
                              title={tr("复制密码")}
                              onClick={() => copyValue(`pw-${acc.id}`, pw)}
                            >
                              {copiedKey === `pw-${acc.id}` ? <Check size={14} /> : <Copy size={14} />}
                            </button>
                          </>
                        )}
                        <button
                          type="button"
                          className="quiet-button joymaas-mini-btn"
                          disabled={pwBusy[acc.id]}
                          onClick={() => togglePassword(acc.id)}
                        >
                          {pw !== undefined ? <EyeOff size={13} /> : <Eye size={13} />}
                          {pwBusy[acc.id] ? tr("获取中…") : pw !== undefined ? tr("隐藏") : tr("查看密码")}
                        </button>
                      </div>
                    </div>
                  )}

                  {(acc.has_email_totp || acc.has_service_totp) && (
                    <div className="joymaas-totp-block">
                      <div className="joymaas-membership-row">
                        <span className="joymaas-row-label">{tr("动态验证码")}</span>
                        <button
                          type="button"
                          className="quiet-button joymaas-mini-btn"
                          disabled={totpBusy[acc.id]}
                          onClick={() => fetchTOTP(acc.id)}
                        >
                          <KeyRound size={13} />
                          {totpBusy[acc.id] ? tr("获取中…") : codes ? tr("刷新验证码") : tr("获取验证码")}
                        </button>
                      </div>
                      {codes && (
                        <div className="joymaas-totp-list">
                          {[
                            { key: "email", label: tr("邮箱验证码"), item: codes.email },
                            { key: "service", label: tr("服务验证码"), item: codes.service },
                          ].map(({ key, label, item }) => {
                            if (!item) return null;
                            const rem = Math.max(0, item.expires_at - nowSec);
                            return (
                              <div key={key} className="joymaas-totp-chip">
                                <span className="joymaas-totp-label">{label}</span>
                                <code className="joymaas-totp-code">{item.code}</code>
                                <span className={`joymaas-totp-ttl${rem <= 5 ? " expiring" : ""}`}>
                                  {rem > 0 ? `${rem}s` : tr("已过期")}
                                </span>
                                <button
                                  type="button"
                                  className="icon-button"
                                  title={tr("复制验证码")}
                                  onClick={() => copyValue(`totp-${acc.id}-${key}`, item.code)}
                                >
                                  {copiedKey === `totp-${acc.id}-${key}` ? <Check size={13} /> : <Copy size={13} />}
                                </button>
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
