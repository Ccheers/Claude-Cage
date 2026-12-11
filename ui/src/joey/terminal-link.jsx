import React, { useCallback, useRef, useState } from "react";
import { Check, Copy, ExternalLink } from "lucide-react";
import { Modal } from "../modal";
import { writeClipboard } from "../api";
import { useTranslation } from "../interface-language.mjs";
import { terminalLinkURL } from "./terminal-link.mjs";
import "./terminal-link.css";

export function useJoeyTerminalLink(onOpenBrowser) {
  const tr = useTranslation();
  const [link, setLink] = useState("");
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState("");
  const openRef = useRef(onOpenBrowser);
  openRef.current = onOpenBrowser;

  const close = useCallback(() => {
    setLink("");
    setCopied(false);
    setError("");
  }, []);
  const ask = useCallback((uri) => {
    if (!terminalLinkURL(uri)) return;
    setLink(uri);
    setCopied(false);
    setError("");
  }, []);
  const copy = async () => {
    try {
      await writeClipboard(link);
      setCopied(true);
    } catch {
      setError(tr("复制失败，请手动选中复制"));
    }
  };
  const open = async () => {
    if (!openRef.current) {
      setError(tr("无法在 Cage 浏览器中打开，请复制链接后粘贴到浏览器。"));
      return;
    }
    try {
      if (!(await openRef.current(link))) {
        setError(tr("无法在 Cage 浏览器中打开，请复制链接后粘贴到浏览器。"));
      } else {
        close();
      }
    } catch {
      setError(tr("无法在 Cage 浏览器中打开，请复制链接后粘贴到浏览器。"));
    }
  };

  const modal = link ? (
    <Modal
      title="打开此终端链接？"
      onClose={close}
      footer={
        <>
          <button type="button" onClick={copy}>
            {copied ? <Check size={14} /> : <Copy size={14} />}
            {tr(copied ? "已复制" : "复制链接")}
          </button>
          <button type="button" className="primary" onClick={open}>
            <ExternalLink size={14} />
            {tr("在 Cage 浏览器中打开")}
          </button>
        </>
      }
    >
      <div className="modal-body terminal-link-dialog">
        <p>{tr("链接会在 Cage 内置浏览器中打开；也可以复制后粘贴到其他浏览器。")}</p>
        <code className="terminal-link-url">{link}</code>
        {error && <p className="terminal-link-error" role="alert">{error}</p>}
      </div>
    </Modal>
  ) : null;

  return { ask, modal };
}
