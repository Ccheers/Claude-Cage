// Cage-Joey landing page: theme toggle, reveal animation and the download
// cards, which read the same signed release list the app's updater uses.
(function () {
  "use strict";

  var root = document.documentElement;
  var themeKey = "joey.cage.theme";

  function applyTheme(theme) {
    root.setAttribute("data-theme", theme);
    root.style.colorScheme = theme;
    var meta = document.getElementById("meta-theme-color");
    if (meta) meta.setAttribute("content", theme === "dark" ? "#14100d" : "#fffefd");
  }

  var toggle = document.querySelector(".theme-toggle");
  if (toggle) {
    toggle.addEventListener("click", function () {
      var next = root.getAttribute("data-theme") === "dark" ? "light" : "dark";
      applyTheme(next);
      try { localStorage.setItem(themeKey, next); } catch (e) {}
    });
  }

  // Reveal on scroll, with a fallback so content never stays hidden.
  var revealed = document.querySelectorAll(".reveal");
  function showAll() { revealed.forEach(function (el) { el.classList.add("is-in"); }); }
  if (!("IntersectionObserver" in window) || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
    showAll();
  } else {
    var observer = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) { entry.target.classList.add("is-in"); observer.unobserve(entry.target); }
      });
    }, { rootMargin: "0px 0px -8% 0px" });
    revealed.forEach(function (el) { observer.observe(el); });
    setTimeout(showAll, 3000);
  }

  // ---- Downloads -----------------------------------------------------------
  var platforms = {
    mac: function (name) { return /-macos-arm64\.dmg$/.test(name); },
    windows: function (name) { return /-windows-amd64-setup\.exe$/.test(name); }
  };

  function formatSize(bytes) {
    if (!(bytes > 0)) return "—";
    var units = ["B", "KB", "MB", "GB"];
    var i = 0;
    while (bytes >= 1024 && i < units.length - 1) { bytes /= 1024; i++; }
    return bytes.toFixed(i >= 2 ? 1 : 0) + " " + units[i];
  }

  function formatDate(value) {
    var date = new Date(value);
    if (isNaN(date.getTime())) return "—";
    return date.getFullYear() + "-" + String(date.getMonth() + 1).padStart(2, "0") + "-" + String(date.getDate()).padStart(2, "0");
  }

  function field(card, name) { return card.querySelector('[data-field="' + name + '"]'); }

  function fill(card, release, asset) {
    field(card, "version").textContent = release.tag_name.replace(/^v/, "");
    field(card, "size").textContent = formatSize(asset.size);
    field(card, "date").textContent = formatDate(release.published_at);
    var link = field(card, "link");
    // Same-origin relative path: the manifest's absolute URL names the
    // production host, which a preview container is not.
    link.href = new URL(asset.browser_download_url).pathname;
    link.setAttribute("download", asset.name);
    link.removeAttribute("aria-disabled");
    var digest = (asset.digest || "").replace(/^sha256:/, "");
    field(card, "digest").textContent = digest ? "SHA-256 " + digest : "";
  }

  function unavailable(card, message) {
    field(card, "link").querySelector("span").textContent = message;
  }

  function detectPlatform() {
    var ua = navigator.userAgent || "";
    if (/Windows/i.test(ua)) return "windows";
    if (/Macintosh|Mac OS X/i.test(ua)) return "mac";
    return "";
  }

  var cards = document.querySelectorAll(".download-card");
  var pill = document.querySelector("[data-latest-version]");
  var primary = document.querySelector("[data-primary-download]");
  var errorBox = document.querySelector("[data-release-error]");

  fetch("./releases/releases.json", { cache: "no-cache" })
    .then(function (response) {
      if (!response.ok) throw new Error("HTTP " + response.status);
      return response.json();
    })
    .then(function (releases) {
      var release = Array.isArray(releases) ? releases.filter(function (r) { return r && !r.draft; })[0] : null;
      if (!release) throw new Error("暂无发布版本");
      var version = release.tag_name.replace(/^v/, "");
      if (pill) pill.textContent = "最新版本 " + version;
      var preferred = detectPlatform();
      cards.forEach(function (card) {
        var platform = card.getAttribute("data-platform");
        var asset = (release.assets || []).filter(function (a) { return platforms[platform](a.name); })[0];
        if (asset) {
          fill(card, release, asset);
          if (platform === preferred && primary) {
            primary.href = field(card, "link").href;
            primary.setAttribute("download", asset.name);
            primary.querySelector("span").textContent = "下载 " + (platform === "mac" ? "macOS" : "Windows") + " 版 " + version;
          }
        } else {
          unavailable(card, "此版本暂未提供该平台");
        }
      });
    })
    .catch(function (error) {
      if (pill) pill.textContent = "版本信息暂不可用";
      cards.forEach(function (card) { unavailable(card, "暂不可下载"); });
      if (errorBox) {
        errorBox.hidden = false;
        errorBox.textContent = "读取发布信息失败（" + error.message + "），请稍后刷新重试。";
      }
    });
})();
