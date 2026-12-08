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
};

export const CLOUD_DEPLOY_TRANSLATION_KEYS = [
  "云端部署进度",
  ...CLOUD_DEPLOY_STEPS.map((step) => step.label),
  "正在下载容器引擎 {0}%",
  "正在下载容器引擎…",
  "正在启动容器引擎…",
  "正在拉取基础镜像…",
  "正在构建系统基础层…",
  "正在安装开发工具…",
  "正在提交环境镜像…",
  "正在初始化并启动服务…",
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

export function cloudPhaseLabel(phase, localize) {
  const value = typeof phase === "string" ? phase : "";
  const uploadPct = parsePercentSuffix(value, "cloud_upload_");
  if (uploadPct !== null) {
    return localize("正在上传部署包 {0}%", String(uploadPct));
  }
  const downloadPct = parsePercentSuffix(value, "cloud_engine_download_");
  if (downloadPct !== null) {
    return localize("正在下载容器引擎 {0}%", String(downloadPct));
  }
  return localize(STATIC_PHASE_LABELS[value] || "正在验证…");
}

function resolveStage(phase, activeDeploy) {
  const uploadPct = parsePercentSuffix(phase, "cloud_upload_");
  if (uploadPct !== null) {
    return { id: "upload", subPercent: uploadPct };
  }
  if (phase === "cloud_install") {
    return { id: "engine_download", subPercent: 0 };
  }
  const downloadPct = parsePercentSuffix(phase, "cloud_engine_download_");
  if (downloadPct !== null) {
    return { id: "engine_download", subPercent: downloadPct };
  }
  switch (phase) {
    case "cloud_engine_download":
      return { id: "engine_download", subPercent: 0 };
    case "cloud_engine_start":
      return { id: "engine_start", subPercent: 30 };
    case "cloud_base_image":
      return { id: "base_image", subPercent: 30 };
    case "cloud_build_base":
      return { id: "build_base", subPercent: 30 };
    case "cloud_build_tools":
      return { id: "build_tools", subPercent: 30 };
    case "cloud_build_commit":
      return { id: "build_commit", subPercent: 40 };
    case "cloud_setup":
      return { id: "setup", subPercent: 35 };
    case "server_handshake":
      return activeDeploy ? { id: "setup", subPercent: 80 } : null;
    default:
      return null;
  }
}

export function cloudDeployProgress(phase, { failed = false, activeDeploy = false } = {}) {
  if (typeof phase !== "string" || !phase) return null;
  const resolved = resolveStage(phase, activeDeploy);
  if (!resolved) return null;
  const activeIndex = CLOUD_DEPLOY_STEPS.findIndex((step) => step.id === resolved.id);
  if (activeIndex < 0) return null;
  const step = CLOUD_DEPLOY_STEPS[activeIndex];
  const percent = Math.round(step.start + ((step.end - step.start) * resolved.subPercent) / 100);
  return {
    percent: Math.max(0, Math.min(100, percent)),
    currentId: step.id,
    failed: Boolean(failed),
    steps: CLOUD_DEPLOY_STEPS.map((item, index) => ({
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
