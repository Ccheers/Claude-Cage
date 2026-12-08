import React, { useCallback, useEffect, useRef, useState } from "react";
import {
  Check,
  CircleAlert,
  Copy,
  ExternalLink,
  LoaderCircle,
  LogIn,
  RotateCw,
  ShieldCheck,
} from "lucide-react";
import { api, writeClipboard } from "../api";
import logo from "../logo.png";
import { useTranslation } from "../interface-language.mjs";
import "./joymaas-login.css";

const POLL_INTERVAL_MS = 1500;

// The controller reports these reasons in Chinese; list them as literals so the
// locale catalogs carry a translation for each.
function authErrorText(error, tr) {
  switch (error) {
    case "":
    case undefined:
    case null:
      return "";
    case "登录请求已超时，请重新登录":
      return tr("登录请求已超时，请重新登录");
    case "已在浏览器中取消 JoyMaaS 登录":
      return tr("已在浏览器中取消 JoyMaaS 登录");
    case "JoyMaaS 登录校验失败，请重试":
      return tr("JoyMaaS 登录校验失败，请重试");
    default:
      return tr(error);
  }
}

export function JoyMaasLoginGate({ initialAuth, onAuthenticated }) {
  const tr = useTranslation();
  const [waiting, setWaiting] = useState(Boolean(initialAuth?.pending));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(initialAuth?.error || "");
  const [authURL, setAuthURL] = useState("");
  const [browserFailed, setBrowserFailed] = useState(false);
  const [copied, setCopied] = useState(false);
  const pollNow = useRef(null);

  useEffect(() => {
    if (!waiting) return;
    let cancelled = false;
    let timer;
    let inFlight = false;
    async function poll() {
      clearTimeout(timer);
      if (inFlight) return;
      inFlight = true;
      try {
        const state = await api("/client/joymaas-auth");
        if (cancelled) return;
        if (state?.authenticated) {
          onAuthenticated(state);
          return;
        }
        if (!state?.pending) {
          // Expired, cancelled in the browser, or failed to verify: stop
          // waiting and offer a fresh login instead of spinning forever.
          setWaiting(false);
          setError(state?.error || "登录请求已超时，请重新登录");
          return;
        }
      } catch (e) {
        if (!cancelled) setError(e.message);
      } finally {
        inFlight = false;
      }
      if (!cancelled) timer = setTimeout(poll, POLL_INTERVAL_MS);
    }
    // Returning from the browser should feel instant, not wait for the next tick.
    const onReturn = () => {
      if (document.visibilityState !== "hidden") void poll();
    };
    pollNow.current = poll;
    timer = setTimeout(poll, POLL_INTERVAL_MS);
    window.addEventListener("focus", onReturn);
    document.addEventListener("visibilitychange", onReturn);
    return () => {
      cancelled = true;
      pollNow.current = null;
      clearTimeout(timer);
      window.removeEventListener("focus", onReturn);
      document.removeEventListener("visibilitychange", onReturn);
    };
  }, [waiting, onAuthenticated]);

  const startLogin = useCallback(async () => {
    if (busy) return;
    setBusy(true);
    setError("");
    setCopied(false);
    try {
      const reply = await api("/client/joymaas-auth/start", {});
      setAuthURL(reply?.auth_url || "");
      setBrowserFailed(reply?.browser_opened === false);
      setWaiting(true);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }, [busy]);

  async function cancelLogin() {
    setWaiting(false);
    setAuthURL("");
    setBrowserFailed(false);
    setCopied(false);
    try {
      await api("/client/joymaas-auth/cancel", {});
    } catch {
      // The request expires on its own; the gate is already idle.
    }
  }

  async function copyLink() {
    if (!authURL) return;
    try {
      await writeClipboard(authURL);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (e) {
      setError(e.message);
    }
  }

  const errorText = authErrorText(error, tr);
  const step = waiting ? 2 : 1;
  const steps = [
    tr("在浏览器中打开 JoyMaaS"),
    tr("使用飞书完成授权"),
    tr("自动返回 Cage 工作台"),
  ];

  return (
    <main className="joymaas-gate" aria-label={tr("登录 JoyMaaS")}>
      <div className="joymaas-gate-glow" aria-hidden="true" />
      <section className="joymaas-card" aria-busy={waiting || busy}>
        <div className="joymaas-mark">
          <img src={logo} alt="" />
          {waiting && <span className="joymaas-mark-pulse" aria-hidden="true" />}
        </div>
        <h1>{tr("登录 JoyMaaS")}</h1>
        <p className="joymaas-intro">
          {tr("请先通过飞书完成 JoyMaaS 登录，然后再进入 Cage 工作台。")}
        </p>

        <ol className="joymaas-steps">
          {steps.map((label, index) => {
            const n = index + 1;
            const status = n < step ? "is-done" : n === step ? "is-active" : "";
            return (
              <li key={label} className={status}>
                <span className="joymaas-step-dot" aria-hidden="true">
                  {n < step ? <Check size={12} strokeWidth={3} /> : n}
                </span>
                <span>{label}</span>
              </li>
            );
          })}
        </ol>

        {errorText && !waiting && (
          <div className="joymaas-alert" role="alert">
            <CircleAlert size={16} aria-hidden="true" />
            <span>{errorText}</span>
          </div>
        )}

        {waiting ? (
          <div className="joymaas-waiting" role="status">
            <div className="joymaas-waiting-head">
              <LoaderCircle className="spin" size={16} aria-hidden="true" />
              <strong>
                {browserFailed
                  ? tr("未能自动打开浏览器")
                  : tr("请在浏览器中完成登录…")}
              </strong>
            </div>
            <p>
              {browserFailed
                ? tr("请复制登录链接，粘贴到浏览器中完成登录。")
                : tr("登录完成后此页面会自动继续，无需手动刷新。")}
            </p>
            <div className="joymaas-waiting-actions">
              {authURL && (
                <button
                  type="button"
                  className={browserFailed ? "primary" : ""}
                  onClick={copyLink}
                >
                  {copied ? <Check size={15} /> : <Copy size={15} />}
                  {copied ? tr("已复制") : tr("复制登录链接")}
                </button>
              )}
              <button type="button" disabled={busy} onClick={startLogin}>
                {busy ? (
                  <LoaderCircle className="spin" size={15} />
                ) : (
                  <RotateCw size={15} />
                )}
                {tr("重新打开浏览器")}
              </button>
            </div>
            <button
              type="button"
              className="joymaas-link-button"
              onClick={cancelLogin}
            >
              {tr("取消")}
            </button>
          </div>
        ) : (
          <button
            type="button"
            className="primary joymaas-primary"
            disabled={busy}
            onClick={startLogin}
          >
            {busy ? (
              <LoaderCircle className="spin" size={17} />
            ) : errorText ? (
              <RotateCw size={17} />
            ) : (
              <LogIn size={17} />
            )}
            {errorText ? tr("重新登录") : tr("使用飞书登录")}
            {!busy && <ExternalLink size={14} className="joymaas-primary-hint" />}
          </button>
        )}

        <p className="joymaas-footnote">
          <ShieldCheck size={14} aria-hidden="true" />
          <span>{tr("登录凭据仅保存在本机，用于自动同步会话记录。")}</span>
        </p>
      </section>
    </main>
  );
}
