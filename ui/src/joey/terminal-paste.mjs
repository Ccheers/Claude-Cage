export function isWindowsTerminalPaste(event, windows, nativeClipboard) {
  if (!windows || !nativeClipboard || event.isComposing) return false;
  const key = (event.key || "").toLowerCase();
  const code = (event.code || "").toLowerCase();
  if (event.ctrlKey && !event.shiftKey && !event.altKey && !event.metaKey)
    return code === "keyv" || key === "v";
  return event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey &&
    (code === "insert" || key === "insert");
}
