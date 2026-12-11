import test from "node:test";
import assert from "node:assert/strict";
import { terminalLinkURL } from "./terminal-link.mjs";

test("terminal links accept only http and https", () => {
  assert.equal(terminalLinkURL("https://accounts.google.com/o/oauth2/auth?a=1"), "https://accounts.google.com/o/oauth2/auth?a=1");
  assert.equal(terminalLinkURL("http://localhost:3000/path"), "http://localhost:3000/path");
  assert.equal(terminalLinkURL("file:///etc/passwd"), "");
  assert.equal(terminalLinkURL("javascript:alert(1)"), "");
  assert.equal(terminalLinkURL("not a url"), "");
});
