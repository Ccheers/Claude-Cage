export const CLOUD_DEPLOY_STEPS = [
  { id: "upload", label: "上传部署包", start: 0, end: 10 },
  { id: "engine_download", label: "下载容器引擎", start: 10, end: 28 },
  { id: "engine_start", label: "启动容器引擎", start: 28, end: 35 },
  { id: "base_image", label: "拉取基础镜像", start: 35, end: 45 },
  { id: "build_base", label: "构建系统基础层", start: 45, end: 60 },
  { id: "build_tools", label: "安装开发工具", start: 60, end: 85 },
  { id: "build_commit", label: "提交环境镜像", start: 85, end: 92 },
  { id: "setup", label: "初始化并启动服务", start: 92, end: 100 },
];

export const CLOUD_UPGRADE_STEPS = [
  { id: "upgrade_upload", label: "上传更新包", start: 0, end: 45 },
  { id: "upgrade_stop", label: "停止旧版服务", start: 45, end: 65 },
  { id: "upgrade_install", label: "替换云端程序", start: 65, end: 85 },
  { id: "upgrade_start", label: "重启云端服务", start: 85, end: 100 },
];

const STATIC_PHASE_LABELS = {
  cloud_install: "正在安装云端环境…",
  cloud_detect: "正在检测服务器…",
  cloud_start: "正在启动服务…",
  cloud_engine_download: "正在下载容器引擎…",
  cloud_engine_start: "正在启动容器引擎…",
  cloud_base_image: "正在拉取基础镜像…",
  cloud_build_base: "正在构建系统基础层…",
  cloud_build_tools: "正在安装开发工具…",
  cloud_build_commit: "正在提交环境镜像…",
  cloud_setup: "正在初始化并启动服务…",
  cloud_upgrade_stop: "正在停止旧版云端服务…",
  cloud_upgrade_install: "正在替换云端程序…",
  cloud_upgrade_start: "正在重启云端服务…",
};

export const CLOUD_DEPLOY_TRANSLATION_KEYS = [
  "云端部署进度",
  "云端更新进度",
  ...CLOUD_DEPLOY_STEPS.map((step) => step.label),
  ...CLOUD_UPGRADE_STEPS.map((step) => step.label),
  "正在下载容器引擎 {0}%",
  "正在下载容器引擎…",
  "正在启动容器引擎…",
  "正在拉取基础镜像…",
  "正在构建系统基础层…",
  "正在安装开发工具…",
  "正在提交环境镜像…",
  "正在初始化并启动服务…",
  "正在上传云端更新包 {0}%",
  "正在停止旧版云端服务…",
  "正在替换云端程序…",
  "正在重启云端服务…",
];

function parsePercentSuffix(phase, prefix) {
  if (!phase.startsWith(prefix)) return null;
  const raw = phase.slice(prefix.length);
  if (!/^\d{1,3}$/.test(raw)) return null;
  const value = Number(raw);
  if (value < 0 || value > 100) return null;
  return value;
}

export function isCloudDeployPhase(phase) {
  if (typeof phase !== "string" || !phase) return false;
  if (parsePercentSuffix(phase, "cloud_upload_") !== null) return true;
  if (parsePercentSuffix(phase, "cloud_engine_download_") !== null) return true;
  return [
    "cloud_install",
    "cloud_engine_download",
    "cloud_engine_start",
    "cloud_base_image",
    "cloud_build_base",
    "cloud_build_tools",
    "cloud_build_commit",
    "cloud_setup",
  ].includes(phase);
}

export function isCloudUpgradePhase(phase) {
  if (typeof phase !== "string" || !phase) return false;
  if (parsePercentSuffix(phase, "cloud_upgrade_upload_") !== null) return true;
  return ["cloud_upgrade_stop", "cloud_upgrade_install", "cloud_upgrade_start"].includes(phase);
}

export function cloudPhaseLabel(phase, localize) {
  const value = typeof phase === "string" ? phase : "";
  const uploadPct = parsePercentSuffix(value, "cloud_upload_");
  if (uploadPct !== null) {
    return localize("正在上传部署包 {0}%", String(uploadPct));
  }
  const upgradeUploadPct = parsePercentSuffix(value, "cloud_upgrade_upload_");
  if (upgradeUploadPct !== null) {
    return localize("正在上传云端更新包 {0}%", String(upgradeUploadPct));
  }
  const downloadPct = parsePercentSuffix(value, "cloud_engine_download_");
  if (downloadPct !== null) {
    return localize("正在下载容器引擎 {0}%", String(downloadPct));
  }
  return localize(STATIC_PHASE_LABELS[value] || "正在验证…");
}

function resolveStage(phase, activeDeploy, activeUpgrade) {
  const upgradeUploadPct = parsePercentSuffix(phase, "cloud_upgrade_upload_");
  if (upgradeUploadPct !== null) {
    return { mode: "upgrade", id: "upgrade_upload", subPercent: upgradeUploadPct };
  }
  switch (phase) {
    case "cloud_upgrade_stop":
      return { mode: "upgrade", id: "upgrade_stop", subPercent: 40 };
    case "cloud_upgrade_install":
      return { mode: "upgrade", id: "upgrade_install", subPercent: 40 };
    case "cloud_upgrade_start":
      return { mode: "upgrade", id: "upgrade_start", subPercent: 40 };
  }
  if (phase === "server_handshake" && activeUpgrade) {
    return { mode: "upgrade", id: "upgrade_start", subPercent: 80 };
  }
  const uploadPct = parsePercentSuffix(phase, "cloud_upload_");
  if (uploadPct !== null) {
    return { mode: "deploy", id: "upload", subPercent: uploadPct };
  }
  if (phase === "cloud_install") {
    return { mode: "deploy", id: "engine_download", subPercent: 0 };
  }
  const downloadPct = parsePercentSuffix(phase, "cloud_engine_download_");
  if (downloadPct !== null) {
    return { mode: "deploy", id: "engine_download", subPercent: downloadPct };
  }
  switch (phase) {
    case "cloud_engine_download":
      return { mode: "deploy", id: "engine_download", subPercent: 0 };
    case "cloud_engine_start":
      return { mode: "deploy", id: "engine_start", subPercent: 30 };
    case "cloud_base_image":
      return { mode: "deploy", id: "base_image", subPercent: 30 };
    case "cloud_build_base":
      return { mode: "deploy", id: "build_base", subPercent: 30 };
    case "cloud_build_tools":
      return { mode: "deploy", id: "build_tools", subPercent: 30 };
    case "cloud_build_commit":
      return { mode: "deploy", id: "build_commit", subPercent: 40 };
    case "cloud_setup":
      return { mode: "deploy", id: "setup", subPercent: 35 };
    case "server_handshake":
      return activeDeploy ? { mode: "deploy", id: "setup", subPercent: 80 } : null;
    default:
      return null;
  }
}

export function cloudDeployProgress(phase, { failed = false, activeDeploy = false, activeUpgrade = false } = {}) {
  if (typeof phase !== "string" || !phase) return null;
  const resolved = resolveStage(phase, activeDeploy, activeUpgrade);
  if (!resolved) return null;
  const list = resolved.mode === "upgrade" ? CLOUD_UPGRADE_STEPS : CLOUD_DEPLOY_STEPS;
  const activeIndex = list.findIndex((step) => step.id === resolved.id);
  if (activeIndex < 0) return null;
  const step = list[activeIndex];
  const percent = Math.round(step.start + ((step.end - step.start) * resolved.subPercent) / 100);
  return {
    mode: resolved.mode,
    ariaLabel: resolved.mode === "upgrade" ? "云端更新进度" : "云端部署进度",
    percent: Math.max(0, Math.min(100, percent)),
    currentId: step.id,
    failed: Boolean(failed),
    steps: list.map((item, index) => ({
      id: item.id,
      label: item.label,
      status:
        index < activeIndex
          ? "done"
          : index === activeIndex
            ? failed
              ? "failed"
              : "active"
            : "pending",
    })),
  };
}
