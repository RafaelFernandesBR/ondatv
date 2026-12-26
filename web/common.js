"use strict";

// Shared helpers for the multi-page IPTV Web UI.
// Accessibility pillar: keyboard navigable, semantic HTML, aria-live announcements.
(function initCommon() {
  const STORAGE = {
    playlist: "playlist",
    tvTarget: "tvTarget",
    catalogReturn: "iptv.catalogReturn",
    catalogCache: "iptv.catalogCache",
    seriesReturn: "iptv.seriesReturn",
    seriesEpisodes: "iptv.seriesEpisodes",
  };

  const $ = (id) => document.getElementById(id);

  function announce(msg) {
    const status = $("status");
    if (!status) return;
    status.textContent = "";
    // Re-setting on the next frame makes screen readers repeat identical messages.
    requestAnimationFrame(() => {
      status.textContent = msg;
    });
  }

  async function api(path, options = {}) {
    const res = await fetch(path, {
      headers: options.body ? { "Content-Type": "application/json" } : undefined,
      ...options,
    });
    if (res.status === 204) return null;
    let data = null;
    try { data = await res.json(); } catch { /* not JSON */ }
    if (!res.ok) throw new Error((data && data.error) || `Erro ${res.status}`);
    return data;
  }

  function remember(key, value) {
    try { localStorage.setItem(key, value); } catch { /* storage unavailable */ }
  }

  function recall(key) {
    try { return localStorage.getItem(key); } catch { return null; }
  }

  function saveSession(key, value) {
    try { sessionStorage.setItem(key, JSON.stringify(value)); } catch { /* storage unavailable */ }
  }

  function loadSession(key) {
    try {
      const raw = sessionStorage.getItem(key);
      return raw ? JSON.parse(raw) : null;
    } catch {
      return null;
    }
  }

  function clearSession(key) {
    try { sessionStorage.removeItem(key); } catch { /* storage unavailable */ }
  }

  function formatDuration(totalSec) {
    const sec = Math.max(0, Math.floor(Number(totalSec) || 0));
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    if (h > 0) return `${h}h ${m}m ${s}s`;
    if (m > 0) return `${m}m ${s}s`;
    return `${s}s`;
  }

  function safeReturnURL(raw, page) {
    if (typeof raw !== "string") return page;
    if (raw !== page && !raw.startsWith(`${page}?`)) return page;
    try {
      const resolved = new URL(raw, window.location.href);
      if (resolved.origin !== window.location.origin) return page;
      if (!resolved.pathname.endsWith(`/${page}`)) return page;
      return `${page}${resolved.search}`;
    } catch {
      return page;
    }
  }

  function safeImageURL(raw) {
    if (typeof raw !== "string" || !raw.trim()) return "";
    try {
      const u = new URL(raw.trim());
      return (u.protocol === "http:" || u.protocol === "https:") ? u.href : "";
    } catch {
      return "";
    }
  }

  function formatEpisodeLabel(ep) {
    const title = (ep && ep.title ? String(ep.title) : "").trim();
    const num = Number(ep && ep.number) || 0;
    if (num <= 0) return title || "Episódio";
    const code = `E${String(num).padStart(2, "0")}`;
    if (!title) return `Episódio ${num}`;
    if (/\b[ST]\d{1,3}\s*E\d{1,4}\b/i.test(title) || new RegExp(`^Epis[oó]dio\\s+0*${num}\\b`, "i").test(title)) {
      return title;
    }
    return `${code} — ${title}`;
  }

  function formatPlayerEpisodeTitle(seriesName, ep) {
    const sName = String(seriesName || "").trim();
    const label = formatEpisodeLabel(ep);
    const rawSeason = ep && ep.season !== undefined ? Number(ep.season) : NaN;
    const num = Number(ep && ep.number) || 0;
    const seTag = Number.isFinite(rawSeason) && rawSeason >= 0 && num > 0
      ? `S${String(rawSeason).padStart(2, "0")}E${String(num).padStart(2, "0")}`
      : "";
    if (!sName) return label;
    if (label.toLowerCase().includes(sName.toLowerCase())) {
      if (seTag && !/\b[ST]\d{1,3}\s*E\d{1,4}\b/i.test(label)) {
        return `${sName} — ${seTag}`;
      }
      return label;
    }
    const rawTitle = (ep && ep.title ? String(ep.title) : "").trim();
    if (seTag && !/\b[ST]\d{1,3}\s*E\d{1,4}\b/i.test(label)) {
      return rawTitle ? `${sName} — ${seTag} — ${rawTitle}` : `${sName} — ${seTag}`;
    }
    return `${sName} — ${label}`;
  }

  window.IPTV = {
    $,
    STORAGE,
    announce,
    api,
    remember,
    recall,
    saveSession,
    loadSession,
    clearSession,
    formatDuration,
    safeReturnURL,
    safeImageURL,
    formatEpisodeLabel,
    formatPlayerEpisodeTitle,
  };
})();
