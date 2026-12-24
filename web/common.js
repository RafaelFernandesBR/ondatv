"use strict";

// Shared helpers for the multi-page IPTV Web UI.
// Accessibility pillar: keyboard navigable, semantic HTML, aria-live announcements.
(function initCommon() {
  const STORAGE = {
    playlist: "playlist",
    tvTarget: "tvTarget",
    catalogReturn: "iptv.catalogReturn",
    catalogCache: "iptv.catalogCache",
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
  };
})();
