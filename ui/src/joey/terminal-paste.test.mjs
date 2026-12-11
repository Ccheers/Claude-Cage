import test from "node:test";
import assert from "node:assert/strict";
import { isWindowsTerminalPaste } from "./terminal-paste.mjs";

const key = (value, extra = {}) => ({ key: value, code: `Key${value.toUpperCase()}`, ...extra });

test("Windows terminal pastes with Ctrl+V and Shift+Insert", () => {
  assert.equal(isWindowsTerminalPaste(key("v", { ctrlKey: true }), true, true), true);
  assert.equal(isWindowsTerminalPaste({ key: "v", code: "KeyV", ctrlKey: true }, true, true), true);
  assert.equal(isWindowsTerminalPaste({ key: "Insert", code: "Insert", shiftKey: true }, true, true), true);
  assert.equal(isWindowsTerminalPaste({ key: "v", code: "KeyV", ctrlKey: true, shiftKey: true }, true, true), false);
});

test("Windows terminal keeps literal Ctrl+V without a native clipboard", () => {
  assert.equal(isWindowsTerminalPaste(key("v", { ctrlKey: true }), true, false), false);
  assert.equal(isWindowsTerminalPaste(key("v", { ctrlKey: true }), false, true), false);
});
