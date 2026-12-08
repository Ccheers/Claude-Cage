import assert from "node:assert/strict";
import test from "node:test";
import { shouldShowJoyMaasGate } from "./joymaas-gate.mjs";

test("the gate blocks only an explicit unauthenticated session", () => {
  assert.equal(shouldShowJoyMaasGate(null, false), false);
  assert.equal(shouldShowJoyMaasGate({ authenticated: true }, false), false);
  assert.equal(shouldShowJoyMaasGate({ authenticated: false }, false), true);
  assert.equal(shouldShowJoyMaasGate({}, false), true);
});

test("native smoke runs bypass the interactive gate", () => {
  assert.equal(shouldShowJoyMaasGate({ authenticated: false }, true), false);
});
