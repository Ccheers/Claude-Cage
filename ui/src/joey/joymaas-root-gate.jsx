// Cage-Joey JoyMaaS sign-in gate for ClientRoot in ../remote-hosts.jsx.
//
// The check starts once the session and interface language are ready. Until
// it answers, an empty shell is shown so the workbench never flashes before
// the gate. An older controller without the endpoint is treated as signed in.
import React, { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { JoyMaasLoginGate } from "./joymaas-login";
import { shouldShowJoyMaasGate } from "./joymaas-gate.mjs";

// Returns an element that must replace ClientRoot's content, or null.
export function useJoyMaasRootGate(sessionReady, refresh) {
  const [auth, setAuth] = useState(null);
  useEffect(() => {
    if (!sessionReady) return;
    let live = true;
    api("/client/joymaas-auth")
      .then((value) => { if (live) setAuth(value); })
      // Only block when the endpoint is available and reports unauthenticated.
      .catch(() => { if (live) setAuth({ authenticated: true }); });
    return () => { live = false; };
  }, [sessionReady]);
  const onAuthenticated = useCallback((value) => {
    setAuth(value);
    void refresh();
  }, [refresh]);
  if (!sessionReady) return null;
  if (!auth) return <div className="client-shell" />;
  if (!shouldShowJoyMaasGate(auth, window.__cageNativeSmoke === true)) return null;
  return (
    <div className="client-shell">
      <JoyMaasLoginGate initialAuth={auth} onAuthenticated={onAuthenticated} />
    </div>
  );
}
