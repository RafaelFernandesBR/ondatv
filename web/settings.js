"use strict";

(function initSettings() {
  const { $, STORAGE, announce, api, remember, recall, formatDuration } = window.IPTV;

  const el = {
    tvDiscoverBtn: $("tv-discover-btn"),
    tvAddBtn: $("tv-add-btn"),
    tvForm: $("tv-form"),
    tvAddress: $("tv-address"),
    tvCancelBtn: $("tv-cancel-btn"),
    emptyTvs: $("empty-tvs"),
    tvList: $("tv-list"),
    defaultTarget: $("default-target"),
    diagDetails: $("diag-details"),
    diagRefreshBtn: $("diag-refresh-btn"),
    diagContent: $("diag-content"),
  };

  const state = {
    tvs: [],
  };

  function currentDefaultTarget() {
    const saved = recall(STORAGE.tvTarget) || "";
    if (saved && state.tvs.some((t) => t.id === saved)) return saved;
    return "";
  }

  function renderDefaultTarget() {
    const current = currentDefaultTarget();
    el.defaultTarget.replaceChildren(
      new Option("Este navegador", ""),
      ...state.tvs.map((t) => new Option(`${t.name} (${t.host})`, t.id)),
    );
    el.defaultTarget.value = current;
  }

  function renderTVs() {
    const defaultId = currentDefaultTarget();
    el.tvList.replaceChildren();
    el.emptyTvs.hidden = state.tvs.length > 0;

    for (const tv of state.tvs) {
      const li = document.createElement("li");
      li.className = "card-item";

      const info = document.createElement("div");
      info.className = "card-info";

      const title = document.createElement("div");
      title.className = "card-title";
      title.append(document.createTextNode(tv.name));
      if (tv.id === defaultId) {
        const badge = document.createElement("span");
        badge.className = "badge";
        badge.textContent = "Destino padrão";
        title.append(badge);
      }

      const meta = document.createElement("div");
      meta.className = "card-meta";
      meta.textContent = tv.host || tv.location || "";

      info.append(title, meta);

      const actions = document.createElement("div");
      actions.className = "card-actions";

      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "btn-danger";
      delBtn.textContent = "Remover";
      delBtn.addEventListener("click", async () => {
        if (!window.confirm(`Remover a TV "${tv.name}"?`)) return;
        try {
          await api(`/api/tvs/${tv.id}`, { method: "DELETE" });
          if (recall(STORAGE.tvTarget) === tv.id) {
            remember(STORAGE.tvTarget, "");
          }
          await loadTVs();
          announce(`TV "${tv.name}" removida.`);
        } catch (e) {
          announce(e.message);
        }
      });

      actions.append(delBtn);
      li.append(info, actions);
      el.tvList.append(li);
    }
  }

  async function loadTVs() {
    try {
      state.tvs = await api("/api/tvs");
      renderDefaultTarget();
      renderTVs();
    } catch (e) {
      announce(e.message);
    }
  }

  function openTVForm() {
    el.tvForm.reset();
    el.tvForm.hidden = false;
    el.tvAddBtn.setAttribute("aria-expanded", "true");
    el.tvAddress.focus();
  }

  function closeTVForm() {
    el.tvForm.hidden = true;
    el.tvAddBtn.setAttribute("aria-expanded", "false");
  }

  el.tvAddBtn.addEventListener("click", () => {
    if (el.tvForm.hidden) openTVForm();
    else closeTVForm();
  });

  el.tvCancelBtn.addEventListener("click", () => {
    closeTVForm();
    el.tvAddBtn.focus();
  });

  el.tvDiscoverBtn.addEventListener("click", async () => {
    el.tvDiscoverBtn.disabled = true;
    announce("Buscando TVs na rede local…");
    try {
      const res = await api("/api/tvs/discover", { method: "POST" });
      state.tvs = res.tvs || [];
      renderDefaultTarget();
      renderTVs();
      if (res.found > 0) {
        announce(`${res.found} TV(s) encontrada(s) na rede.`);
      } else {
        announce("Nenhuma TV nova encontrada automaticamente. Você pode usar Adicionar TV por IP.");
      }
    } catch (e) {
      announce(e.message);
    } finally {
      el.tvDiscoverBtn.disabled = false;
    }
  });

  el.tvForm.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const address = el.tvAddress.value.trim();
    if (!address) return;
    announce(`Conectando à TV em ${address}…`);
    try {
      const tv = await api("/api/tvs", {
        method: "POST",
        body: JSON.stringify({ address }),
      });
      closeTVForm();
      await loadTVs();
      announce(`TV "${tv.name}" adicionada.`);
      el.tvAddBtn.focus();
    } catch (e) {
      announce(e.message);
    }
  });

  el.defaultTarget.addEventListener("change", () => {
    remember(STORAGE.tvTarget, el.defaultTarget.value);
    renderTVs();
    const tv = state.tvs.find((t) => t.id === el.defaultTarget.value);
    if (tv) {
      announce(`Destino padrão alterado para TV ${tv.name}.`);
    } else {
      announce("Destino padrão alterado para este navegador.");
    }
  });

  // ---- Server diagnostics ----

  function makeStat(label, value) {
    const box = document.createElement("div");
    box.className = "diag-stat";
    const dt = document.createElement("dt");
    dt.textContent = label;
    const dd = document.createElement("dd");
    dd.textContent = String(value);
    box.append(dt, dd);
    return box;
  }

  async function loadDiagnostics() {
    el.diagRefreshBtn.disabled = true;
    try {
      const snap = await api("/api/diagnostics");
      el.diagContent.replaceChildren();

      const dl = document.createElement("dl");
      dl.className = "diag-grid";
      const c = snap.counters || {};
      dl.append(
        makeStat("Tempo ativo", formatDuration(snap.uptimeSec)),
        makeStat("Relays ativos", (snap.activeRelays || []).length),
        makeStat("Reconexões relay", c.relayReconnects || 0),
        makeStat("Retries proxy", c.totalRetries || 0),
        makeStat("Stalls", c.relayStalls || 0),
        makeStat("Erros upstream", c.upstreamErrors || 0),
      );
      el.diagContent.append(dl);

      const events = (snap.recentEvents || []).slice(0, 15);
      if (events.length > 0) {
        const h = document.createElement("h3");
        h.textContent = "Eventos recentes";
        const ul = document.createElement("ul");
        ul.className = "diag-events";
        for (const ev of events) {
          const li = document.createElement("li");
          const parts = [ev.kind, ev.reason];
          if (ev.host) parts.push(ev.host);
          if (ev.status) parts.push(`HTTP ${ev.status}`);
          li.textContent = parts.filter(Boolean).join(" — ");
          ul.append(li);
        }
        el.diagContent.append(h, ul);
      } else {
        const p = document.createElement("p");
        p.className = "hint";
        p.textContent = "Nenhum evento de instabilidade registrado.";
        el.diagContent.append(p);
      }
      announce("Diagnóstico atualizado.");
    } catch (e) {
      el.diagContent.replaceChildren();
      const p = document.createElement("p");
      p.className = "hint";
      p.textContent = `Diagnóstico indisponível: ${e.message}`;
      el.diagContent.append(p);
    } finally {
      el.diagRefreshBtn.disabled = false;
    }
  }

  el.diagDetails.addEventListener("toggle", () => {
    if (el.diagDetails.open) loadDiagnostics();
  });

  el.diagRefreshBtn.addEventListener("click", loadDiagnostics);

  loadTVs();
})();
