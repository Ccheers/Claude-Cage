// Cage-Joey cloud deployment progress bar for the remote host card in
// ../remote-hosts.jsx. The hook keeps its state in the always-mounted
// Environment component; the bar itself is purely presentational.
import React, { useEffect, useState } from "react";
import { useTranslation } from "../interface-language.mjs";
import { cloudDeployProgress, isCloudDeployPhase, isCloudUpgradePhase } from "./cloud-deploy-progress.mjs";
import "./cloud-deploy-progress.css";

export { cloudPhaseLabel } from "./cloud-deploy-progress.mjs";

// Returns the progress model while the selected host is connecting or failed,
// otherwise null. A connection that reported any deployment checkpoint is
// remembered so its later phases render as an active deployment.
export function useCloudDeployProgress(connection, connectionHostID, selected) {
  const [deployConnectionID, setDeployConnectionID] = useState("");
  const [upgradeConnectionID, setUpgradeConnectionID] = useState("");
  const phase = connection?.phase || "";
  useEffect(() => {
    if (connection?.connection_id && isCloudDeployPhase(phase) && connection.connection_id !== deployConnectionID) {
      setDeployConnectionID(connection.connection_id);
    }
    if (connection?.connection_id && isCloudUpgradePhase(phase) && connection.connection_id !== upgradeConnectionID) {
      setUpgradeConnectionID(connection.connection_id);
    }
  }, [connection?.connection_id, phase, deployConnectionID, upgradeConnectionID]);
  const activeDeploy = Boolean(connection?.connection_id && connection.connection_id === deployConnectionID);
  const activeUpgrade = Boolean(connection?.connection_id && connection.connection_id === upgradeConnectionID);
  return (!connectionHostID || connectionHostID === selected) &&
    (connection?.state === "connecting" || connection?.state === "failed")
    ? cloudDeployProgress(phase, { failed: connection?.state === "failed", activeDeploy, activeUpgrade })
    : null;
}

export function CloudDeployProgress({ progress, label }) {
  const tr = useTranslation();
  if (!progress) return null;
  return (
    <div
      className={`cloud-deploy-progress${progress.failed ? " is-failed" : ""}`}
      role="status"
      aria-live="polite"
    >
      <div className="cloud-deploy-header">
        <span>{label}</span>
        <strong>{progress.percent}%</strong>
      </div>
      <div
        className="cloud-deploy-meter"
        role="progressbar"
        aria-valuenow={progress.percent}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-label={tr(progress.ariaLabel || "云端部署进度")}
      >
        <span style={{ width: `${progress.percent}%` }} />
      </div>
      <ol className="cloud-deploy-steps">
        {progress.steps.map((step) => (
          <li
            key={step.id}
            className={`is-${step.status}`}
            aria-current={step.status === "active" ? "step" : undefined}
          >
            <span className="cloud-deploy-dot" aria-hidden="true" />
            <span>{tr(step.label)}</span>
          </li>
        ))}
      </ol>
    </div>
  );
}
