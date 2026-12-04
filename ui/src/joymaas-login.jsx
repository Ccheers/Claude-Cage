import React, { useEffect, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { api } from "./api";
import logo from "./logo.png";
import { useTranslation } from "./interface-language.mjs";

export function JoyMaasLoginGate({ initialAuth, onAuthenticated }) {
  const tr = useTranslation();
  const [waiting, setWaiting] = useState(Boolean(initialAuth?.pending));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(initialAuth?.error || "");

  useEffect(() => {
    if (!waiting) return;
    let cancelled = false;
    let timer;
    async function poll() {
      try {
        const state = await api("/client/joymaas-auth");
        if (cancelled) return;
        if (state?.authenticated) {
          onAuthenticated(state);
          return;
        }
        if (state?.error) {
          setError(state.error);
          setWaiting(false);
          return;
        }
      } catch (e) {
        if (!cancelled) setError(e.message);
      }
      if (!cancelled) timer = setTimeout(poll, 1500);
    }
    timer = setTimeout(poll, 1500);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [waiting, onAuthenticated]);

  async function startLogin() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await api("/client/joymaas-auth/start", {});
      setWaiting(true);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="environment-home" aria-label={tr("登录 JoyMaaS")}>
      <div className="environment-hero">
        <img className="environment-logo" src={logo} alt="Cage" />
        <h1>{tr("登录 JoyMaaS")}</h1>
        <p>{tr("请先通过飞书完成 JoyMaaS 登录，然后再进入 Cage 工作台。")}</p>
        {error && (
          <p className="error-message" role="alert">
            {tr(error)}
          </p>
        )}
        <div className="environment-actions">
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={startLogin}
          >
            {busy || waiting ? <LoaderCircle className="spin" size={16} /> : null}
            {waiting ? tr("请在浏览器中完成登录…") : tr("登录 JoyMaaS")}
          </button>
        </div>
      </div>
    </main>
  );
}
