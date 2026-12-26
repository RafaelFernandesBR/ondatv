"use strict";

(function initCatalog() {
  const { $, STORAGE, announce, api, remember, recall, saveSession, loadSession, clearSession, safeImageURL } = window.IPTV;

  const el = {
    noPlaylists: $("no-playlists"),
    catalogSection: $("catalog-section"),
    playlist: $("playlist"),
    category: $("category"),
    search: $("search"),
    browseForm: $("browse-form"),
    resultsHeading: $("results-heading"),
    results: $("results"),
    more: $("more"),
  };

  const PAGE = 50;

  const state = {
    playlists: [],
    kind: "live",
    offset: 0,
    total: 0,
    hasMore: false,
    items: [],
  };

  function currentPlaylist() {
    return state.playlists.find((p) => p.id === el.playlist.value) || null;
  }

  function buildCatalogURL(loaded) {
    const p = currentPlaylist();
    const qs = new URLSearchParams();
    if (p) qs.set("playlist", p.id);
    if (state.kind !== "live") qs.set("kind", state.kind);
    if (el.category.value) qs.set("category", el.category.value);
    if (el.search.value.trim()) qs.set("q", el.search.value.trim());
    if (loaded) qs.set("loaded", "1");
    const s = qs.toString();
    return s ? `index.html?${s}` : "index.html";
  }

  function syncURL(loaded) {
    const next = buildCatalogURL(loaded);
    try {
      history.replaceState(null, "", next);
    } catch { /* ignore history restrictions */ }
    saveSession(STORAGE.catalogReturn, next);
  }

  function cacheKey() {
    const p = currentPlaylist();
    return {
      playlistId: p ? p.id : "",
      kind: state.kind,
      category: el.category.value,
      q: el.search.value.trim(),
    };
  }

  function persistCache(lastItemId) {
    const existing = loadSession(STORAGE.catalogCache);
    const keepLast = lastItemId !== undefined
      ? lastItemId
      : (existing && existing.lastItemId) || null;
    saveSession(STORAGE.catalogCache, {
      ...cacheKey(),
      items: state.items,
      offset: state.offset,
      total: state.total,
      hasMore: state.hasMore,
      lastItemId: keepLast,
    });
  }

  function matchesCache(cached) {
    if (!cached || !Array.isArray(cached.items)) return false;
    const key = cacheKey();
    return cached.playlistId === key.playlistId &&
      cached.kind === key.kind &&
      cached.category === key.category &&
      cached.q === key.q;
  }

  function setKindRadio(kind) {
    state.kind = (kind === "movie" || kind === "series") ? kind : "live";
    document.querySelectorAll('input[name="kind"]').forEach((r) => {
      r.checked = r.value === state.kind;
    });
  }

  function renderItems(items) {
    const p = currentPlaylist();
    if (!p) return null;
    let first = null;
    for (const it of items) {
      const li = document.createElement("li");
      const link = document.createElement("a");
      link.className = "result-link";
      const itemKind = it.kind || state.kind;
      if (itemKind === "series") {
        const qs = new URLSearchParams({
          playlist: p.id,
          series: it.id,
          name: it.name,
        });
        link.href = `series.html?${qs.toString()}`;
      } else {
        const qs = new URLSearchParams({
          playlist: p.id,
          kind: itemKind,
          item: it.id,
          name: it.name,
        });
        link.href = `player.html?${qs.toString()}`;
      }
      link.dataset.itemId = it.id;

      const logoURL = safeImageURL(it.logo);
      if (logoURL) {
        const img = document.createElement("img");
        img.alt = ""; // item name already conveys meaning
        img.loading = "lazy";
        img.src = logoURL;
        img.addEventListener("error", () => img.remove());
        link.append(img);
      }

      const span = document.createElement("span");
      span.textContent = it.name;
      link.append(span);

      link.addEventListener("click", () => {
        syncURL(true);
        persistCache(it.id);
      });

      li.append(link);
      el.results.append(li);
      first = first || link;
    }
    return first;
  }

  async function loadCategories(wantedCategory) {
    const p = currentPlaylist();
    el.results.replaceChildren();
    el.more.hidden = true;
    state.items = [];
    state.offset = 0;
    state.total = 0;
    state.hasMore = false;
    if (!p) return;

    announce("Carregando categorias…");
    try {
      const cats = await api(`/api/playlists/${encodeURIComponent(p.id)}/categories?kind=${encodeURIComponent(state.kind)}`);
      el.category.replaceChildren(
        new Option("Todas (use a busca)", ""),
        ...cats.map((c) => new Option(c.name, c.id)),
      );
      if (wantedCategory && cats.some((c) => c.id === wantedCategory)) {
        el.category.value = wantedCategory;
      }
      announce(`${cats.length} categoria(s) carregada(s).`);
    } catch (e) {
      announce(e.message);
    }
  }

  async function fetchItems(first) {
    const p = currentPlaylist();
    if (!p) return;
    if (first) {
      state.offset = 0;
      state.items = [];
      el.results.replaceChildren();
    }
    const params = new URLSearchParams({
      kind: state.kind,
      category: el.category.value,
      q: el.search.value.trim(),
      offset: String(state.offset),
      limit: String(PAGE),
    });
    announce("Carregando…");
    try {
      const page = await api(`/api/playlists/${encodeURIComponent(p.id)}/items?${params}`);
      const firstNew = renderItems(page.items);
      state.items.push(...page.items);
      state.offset += page.items.length;
      state.total = page.total;
      state.hasMore = Boolean(page.hasMore);
      el.more.hidden = !state.hasMore;
      syncURL(true);
      persistCache(null);
      announce(first
        ? `${page.total} resultado(s). Mostrando ${state.offset}.`
        : `Mostrando ${state.offset} de ${page.total}.`);
      if (first) el.resultsHeading.focus();
      else if (firstNew) firstNew.focus();
    } catch (e) {
      announce(e.message);
    }
  }

  function restoreCachedResults(cached) {
    state.items = cached.items.slice();
    state.offset = cached.offset || state.items.length;
    state.total = cached.total || state.items.length;
    state.hasMore = Boolean(cached.hasMore);
    el.results.replaceChildren();
    renderItems(state.items);
    el.more.hidden = !state.hasMore;
    announce(`${state.total} resultado(s). Mostrando ${state.offset}.`);

    if (cached.lastItemId) {
      const links = el.results.querySelectorAll("a.result-link");
      for (const link of links) {
        if (link.dataset.itemId === cached.lastItemId) {
          link.focus();
          return;
        }
      }
    }
    el.resultsHeading.focus();
  }

  async function bootstrap() {
    const qs = new URLSearchParams(location.search);
    const urlPlaylist = qs.get("playlist");
    const urlKind = qs.get("kind");
    const urlCategory = qs.get("category") || "";
    const urlQuery = qs.get("q") || "";
    const urlLoaded = qs.get("loaded") === "1";

    try {
      state.playlists = await api("/api/playlists");
    } catch (e) {
      announce(e.message);
      return;
    }

    if (state.playlists.length === 0) {
      el.noPlaylists.hidden = false;
      el.catalogSection.hidden = true;
      announce("Nenhuma lista cadastrada. Acesse Listas para adicionar.");
      return;
    }

    el.noPlaylists.hidden = true;
    el.catalogSection.hidden = false;
    el.playlist.replaceChildren(...state.playlists.map((p) => new Option(p.name, p.id)));

    const wantedPlaylist = urlPlaylist || recall(STORAGE.playlist);
    if (wantedPlaylist && state.playlists.some((p) => p.id === wantedPlaylist)) {
      el.playlist.value = wantedPlaylist;
    }
    remember(STORAGE.playlist, el.playlist.value);

    setKindRadio(urlKind);
    el.search.value = urlQuery;

    await loadCategories(urlCategory);

    const cached = loadSession(STORAGE.catalogCache);
    if (matchesCache(cached) && cached.items.length > 0) {
      restoreCachedResults(cached);
    } else if (urlLoaded) {
      await fetchItems(true);
    }
  }

  el.playlist.addEventListener("change", () => {
    remember(STORAGE.playlist, el.playlist.value);
    clearSession(STORAGE.catalogCache);
    clearSession(STORAGE.seriesReturn);
    clearSession(STORAGE.seriesEpisodes);
    el.search.value = "";
    syncURL(false);
    loadCategories("");
  });

  document.querySelectorAll('input[name="kind"]').forEach((r) => {
    r.addEventListener("change", () => {
      state.kind = r.value;
      clearSession(STORAGE.catalogCache);
      clearSession(STORAGE.seriesReturn);
      clearSession(STORAGE.seriesEpisodes);
      syncURL(false);
      loadCategories("");
    });
  });

  el.browseForm.addEventListener("submit", (ev) => {
    ev.preventDefault();
    fetchItems(true);
  });

  el.more.addEventListener("click", () => fetchItems(false));

  bootstrap();
})();
