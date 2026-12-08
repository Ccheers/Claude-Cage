// Native smoke runs start from a fresh profile and cannot complete the
// interactive JoyMaaS login. The shell marks them so build acceptance can
// reach the workbench bridge instead of stopping at the gate.
export function shouldShowJoyMaasGate(auth, smoke) {
  return Boolean(auth && !auth.authenticated && !smoke);
}
