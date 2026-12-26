"use strict";

(function initLists() {
  const { $, STORAGE, announce, api, remember, recall, clearSession } = window.IPTV;

  const el = {
    addBtn: $("add-btn"),
    form: $("playlist-form"),
    formTitle: $("form-title"),
    cancelBtn: $("cancel-btn"),
    emptyLists: $("empty-lists"),
    list: $("playlist-list"),
    name: $("f-name"),
    url: $("f-url"),
    host: $("f-host"),
    user: $("f-user"),
    pass: $("f-pass"),
  };

  const state = {
    playlists: [],
    editingId: null,
  };

  function activePlaylistId() {
    const saved = recall(STORAGE.playlist);
    if (saved && state.playlists.some((p) => p.id === saved)) return saved;
    return state.playlists.length > 0 ? state.playlists[0].id : "";
  }

  function openForm(playlist, focusInput = true) {
    state.editingId = playlist ? playlist.id : null;
    el.formTitle.textContent = playlist ? "Editar lista" : "Adicionar lista";
    el.form.reset();
    if (playlist) {
      el.name.value = playlist.name;
      el.url.value = playlist.url || "";
      el.host.value = playlist.host || "";
      el.user.value = playlist.username || "";
      el.pass.placeholder = playlist.hasPassword ? "Deixe em branco para manter" : "";
    } else {
      el.pass.placeholder = "";
    }
    el.form.hidden = false;
    el.addBtn.setAttribute("aria-expanded", "true");
    if (focusInput) el.name.focus();
  }

  function closeForm() {
    state.editingId = null;
    el.form.hidden = true;
    el.addBtn.setAttribute("aria-expanded", "false");
  }

  function formatMeta(p) {
    const parts = [];
    parts.push(p.kind === "xtream" ? "Xtream" : "M3U");
    if (p.host) parts.push(p.host);
    else if (p.url) parts.push(p.url);
    if (p.username) parts.push(`usuário: ${p.username}`);
    return parts.join(" • ");
  }

  function renderPlaylists() {
    const activeId = activePlaylistId();
    el.list.replaceChildren();
    el.emptyLists.hidden = state.playlists.length > 0;

    for (const p of state.playlists) {
      const li = document.createElement("li");
      li.className = "card-item";

      const info = document.createElement("div");
      info.className = "card-info";

      const title = document.createElement("div");
      title.className = "card-title";
      title.append(document.createTextNode(p.name));
      if (p.id === activeId) {
        const badge = document.createElement("span");
        badge.className = "badge";
        badge.textContent = "Ativa";
        title.append(badge);
      }

      const meta = document.createElement("div");
      meta.className = "card-meta";
      meta.textContent = formatMeta(p);

      info.append(title, meta);

      const actions = document.createElement("div");
      actions.className = "card-actions";

      const useBtn = document.createElement("button");
      useBtn.type = "button";
      useBtn.textContent = "Usar no catálogo";
      useBtn.addEventListener("click", () => {
        remember(STORAGE.playlist, p.id);
        clearSession(STORAGE.catalogCache);
        clearSession(STORAGE.catalogReturn);
        clearSession(STORAGE.seriesReturn);
        clearSession(STORAGE.seriesEpisodes);
        window.location.href = `index.html?playlist=${encodeURIComponent(p.id)}`;
      });

      const refreshBtn = document.createElement("button");
      refreshBtn.type = "button";
      refreshBtn.textContent = "Atualizar";
      refreshBtn.addEventListener("click", async () => {
        refreshBtn.disabled = true;
        refreshBtn.textContent = "Atualizando…";
        announce(`Atualizando lista "${p.name}"…`);
        try {
          await api(`/api/playlists/${p.id}/refresh`, { method: "POST" });
          clearSession(STORAGE.catalogCache);
          clearSession(STORAGE.seriesReturn);
          clearSession(STORAGE.seriesEpisodes);
          announce(`Lista "${p.name}" atualizada.`);
        } catch (e) {
          announce(`Não foi possível atualizar "${p.name}": ${e.message}`);
        } finally {
          refreshBtn.disabled = false;
          refreshBtn.textContent = "Atualizar";
        }
      });

      const editBtn = document.createElement("button");
      editBtn.type = "button";
      editBtn.textContent = "Editar";
      editBtn.addEventListener("click", () => openForm(p));

      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "btn-danger";
      delBtn.textContent = "Remover";
      delBtn.addEventListener("click", async () => {
        if (!window.confirm(`Remover a lista "${p.name}"?`)) return;
        try {
          await api(`/api/playlists/${p.id}`, { method: "DELETE" });
          if (recall(STORAGE.playlist) === p.id) {
            remember(STORAGE.playlist, "");
          }
          clearSession(STORAGE.catalogCache);
          clearSession(STORAGE.seriesReturn);
          clearSession(STORAGE.seriesEpisodes);
          if (state.editingId === p.id) closeForm();
          await loadPlaylists(false);
          announce(`Lista "${p.name}" removida.`);
        } catch (e) {
          announce(e.message);
        }
      });

      actions.append(useBtn, refreshBtn, editBtn, delBtn);
      li.append(info, actions);
      el.list.append(li);
    }
  }

  async function loadPlaylists(autoOpenEmpty = true) {
    try {
      state.playlists = await api("/api/playlists");
      renderPlaylists();
      if (state.playlists.length > 0) {
        announce(`${state.playlists.length} lista(s) cadastrada(s).`);
      } else {
        announce("Nenhuma lista cadastrada.");
        if (autoOpenEmpty) openForm(null, false);
      }
    } catch (e) {
      announce(e.message);
    }
  }

  el.addBtn.addEventListener("click", () => {
    if (!el.form.hidden && !state.editingId) {
      closeForm();
    } else {
      openForm(null, true);
    }
  });

  el.cancelBtn.addEventListener("click", () => {
    closeForm();
    el.addBtn.focus();
  });

  el.form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const body = {
      name: el.name.value,
      url: el.url.value,
      host: el.host.value,
      username: el.user.value,
      password: el.pass.value,
    };
    // Typing a server means the user wants Xtream; a link alone is auto-detected.
    if (body.host) body.kind = "xtream";

    try {
      const path = state.editingId ? `/api/playlists/${state.editingId}` : "/api/playlists";
      const saved = await api(path, {
        method: state.editingId ? "PUT" : "POST",
        body: JSON.stringify(body),
      });
      closeForm();
      remember(STORAGE.playlist, saved.id);
      clearSession(STORAGE.catalogCache);
      await loadPlaylists(false);
      announce(`Lista "${saved.name}" salva.`);
      el.addBtn.focus();
    } catch (e) {
      announce(e.message);
    }
  });

  loadPlaylists(true);
})();
