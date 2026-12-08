// Cage-Joey: the JoyMaaS sign-in (see joymaas-login.jsx) also provides the
// Cage account, so AccountGate in ../account.jsx can create or unlock it
// without a password. Everything JoyMaaS-specific about the gate lives here;
// account.jsx only calls the hook and renders the two components.
import React, { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { localizeBackendMessage } from "../backend-message.mjs";
import { translate, useTranslation } from "../interface-language.mjs";
import "./joymaas-account.css";

// The Cage username and the password derived from the JoyMaaS user ID. null
// when JoyMaaS is not signed in or the controller predates it.
function useJoyMaasAccountIdentity(binding) {
  const [identity, setIdentity] = useState(null);
  useEffect(() => {
    let live = true;
    api("/client/joymaas-auth")
      .then((auth) => {
        const value = auth?.authenticated && auth.account?.password && auth.account?.username ? auth.account : null;
        if (live) setIdentity((previous) => previous?.password === value?.password && previous?.username === value?.username ? previous : value);
      })
      .catch(() => { if (live) setIdentity(null); });
    return () => { live = false; };
  }, [binding]);
  return identity;
}

// gate carries AccountGate's state and the account.jsx helpers:
// { account, act, refresh, deviceSupport, busy, setBusy, setError,
//   setDeviceNotice, localDesktop, trustedLogin }.
export function useJoyMaasAccountGate(gate) {
  const { account, act, refresh, deviceSupport, busy, setBusy, setError, setDeviceNotice, localDesktop, trustedLogin } = gate;
  const tr = useTranslation();
  const identity = useJoyMaasAccountIdentity(account?.device_binding);
  const attempt = useRef("");
  const [bindNeeded, setBindNeeded] = useState(false);
  const [usePassword, setUsePassword] = useState(false);
  const enter = async () => {
    if (!account || !identity) return;
    const { username: name, password: secret } = identity;
    setBusy(true); setError("");
    try {
      if (!account.exists) {
        await act("create", { username: name, password: secret, confirm_password: secret }, { showRecovery: false });
        if (localDesktop()) {
          try { await trustedLogin("enable", secret); await refresh(); }
          catch { /* Remember me is optional: the JoyMaaS identity unlocks again. */ }
        }
      } else {
        await act("unlock", { password: secret });
      }
    } catch (e) {
      if (account.exists) {
        // The account still uses a password chosen before JoyMaaS sign-in.
        setBindNeeded(true);
        setUsePassword(true);
      } else setError(e.message);
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => {
    if (!account || account.unlocked || !identity || busy) return;
    // A manual lock still asks for a click; remember-me and the system
    // keychain unlock first when they are set up.
    if (account.trusted_local || account.require_authentication) return;
    if (localDesktop() && account.trusted_login) return;
    if (account.devices?.automatic) {
      // Wait for the keychain check; let it unlock when its credential exists.
      if (deviceSupport === null) return;
      if (deviceSupport?.supported && deviceSupport.device_status?.automatic === "available") return;
    }
    const key = `${account.device_binding}:${account.exists}`;
    if (attempt.current === key) return;
    attempt.current = key;
    void enter();
  }, [account?.unlocked, account?.exists, account?.device_binding, account?.trusted_local, account?.trusted_login, account?.require_authentication, account?.devices?.automatic, deviceSupport, identity, busy]);
  const active = Boolean(account && identity && !account.trusted_local && !usePassword);
  return {
    active,
    identity,
    bindNeeded,
    enter,
    intro: active ? tr("已通过 JoyMaaS 登录为 {0}，无需输入密码。", identity.username) : "",
    usePasswordInstead() {
      setError("");
      setUsePassword(true);
    },
    // After a password login, switch the account over to the JoyMaaS identity
    // once. Returns the password that now unlocks the account.
    async bindAfterPasswordLogin(password) {
      if (!identity || password === identity.password) return password;
      try {
        await act("password", { old_password: password, password: identity.password, confirm_password: identity.password });
        setBindNeeded(false);
        return identity.password;
      } catch (e) {
        setDeviceNotice(translate("已登录，未能切换为 JoyMaaS 身份登录：{0}。下次解锁时会再试。", e.message));
        return password;
      }
    },
  };
}

export function JoyMaasAccountEntry({ joy, creating, busy, error, connectionError }) {
  const tr = useTranslation();
  if (!joy.active) return null;
  return (
    <div className="account-joymaas">
      {(error || connectionError) && (
        <p className="account-error" role="alert">
          {localizeBackendMessage(error || connectionError, tr)}
        </p>
      )}
      <button className="primary account-submit" disabled={busy} onClick={() => void joy.enter()}>
        {busy
          ? creating ? tr("正在为 {0} 创建账户…", joy.identity.username) : tr("正在使用 JoyMaaS 身份登录…")
          : creating ? (error ? tr("重试") : tr("创建账户")) : tr("使用 JoyMaaS 身份解锁")}
      </button>
      {!creating && (
        <button type="button" className="text-button" disabled={busy} onClick={joy.usePasswordInstead}>
          {tr("改用账户密码")}
        </button>
      )}
    </div>
  );
}

export function JoyMaasBindNotice({ joy, creating }) {
  const tr = useTranslation();
  if (!joy.bindNeeded || creating) return null;
  return <p className="field-help" role="status">{tr("这个账户仍在使用原来的密码。输入一次原密码后，之后会自动使用 JoyMaaS 身份登录。")}</p>;
}
