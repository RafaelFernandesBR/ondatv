"use strict";

(function initSeries() {
  const {
    $,
    STORAGE,
    announce,
    api,
    saveSession,
    loadSession,
    safeReturnURL,
    safeImageURL,
    formatEpisodeLabel,
    formatPlayerEpisodeTitle,
  } = window.IPTV;

  const el = {
    backLink: $("back-link"),
    noSeries: $("no-series"),
    noSeriesHeading: $("no-series-heading"),
    noSeriesMsg: $("no-series-msg"),
    seriesSection: $("series-section"),
    seriesCover: $("series-cover"),
    seriesTitle: $("series-title"),
    seriesMeta: $("series-meta"),
    seriesPlot: $("series-plot"),
    seasonBar: $("season-bar"),
    season: $("season"),
    seasonOverview: $("season-overview"),
    noEpisodes: $("no-episodes"),
    episodesHeading: $("episodes-heading"),
    episodes: $("episodes"),
  };

  const state = {
    playlistId: "",
    seriesId: "",
    seriesName: "",
    details: null,
  };

  function buildSeriesURL(seasonNumber) {
    const qs = new URLSearchParams({
      playlist: state.playlistId,
      series: state.seriesId,
    });
    if (state.seriesName) qs.set("name", state.seriesName);
    if (seasonNumber !== undefined && seasonNumber !== null && String(seasonNumber) !== "") {
      qs.set("season", String(seasonNumber));
    }
    return `series.html?${qs.toString()}`;
  }

  function syncSeriesURL(seasonNumber) {
    const next = buildSeriesURL(seasonNumber);
    try {
      history.replaceState(null, "", next);
    } catch { /* ignore history restrictions */ }
    saveSession(STORAGE.seriesReturn, next);
  }

  function selectedSeason() {
    if (!state.details || !Array.isArray(state.details.seasons)) return null;
    const wanted = String(el.season.value);
    return state.details.seasons.find((s) => String(s.number) === wanted) || state.details.seasons[0] || null;
  }

  function persistSeasonContext(seasonObj, lastEpisodeId) {
    const episodes = Array.isArray(seasonObj.episodes) ? seasonObj.episodes : [];
    saveSession(STORAGE.seriesEpisodes, {
      playlistId: state.playlistId,
      seriesId: state.seriesId,
      seriesName: state.seriesName,
      season: String(seasonObj.number),
      lastEpisodeId: lastEpisodeId || null,
      episodes: episodes.map((ep) => ({
        id: ep.id,
        label: formatEpisodeLabel(ep),
        name: formatPlayerEpisodeTitle(state.seriesName, ep),
      })),
    });
  }

  function renderSeason(seasonObj, focusMode) {
    el.episodes.replaceChildren();
    if (!seasonObj) {
      el.seasonBar.hidden = true;
      el.seasonOverview.hidden = true;
      el.episodesHeading.hidden = true;
      el.noEpisodes.hidden = false;
      announce("Nenhum episódio disponível para esta série.");
      return;
    }

    el.noEpisodes.hidden = true;
    el.episodesHeading.hidden = false;
    el.seasonOverview.textContent = seasonObj.overview || "";
    el.seasonOverview.hidden = !seasonObj.overview;

    const episodes = Array.isArray(seasonObj.episodes) ? seasonObj.episodes : [];
    el.episodesHeading.textContent = `${seasonObj.name} — ${episodes.length} episódio(s)`;

    for (const ep of episodes) {
      const li = document.createElement("li");
      const link = document.createElement("a");
      link.className = "result-link";
      const fullName = formatPlayerEpisodeTitle(state.seriesName, ep);
      const qs = new URLSearchParams({
        playlist: state.playlistId,
        kind: "series",
        item: ep.id,
        name: fullName,
        series: state.seriesId,
        season: String(seasonObj.number),
      });
      link.href = `player.html?${qs.toString()}`;
      link.dataset.episodeId = ep.id;

      const thumbURL = safeImageURL(ep.logo);
      if (thumbURL) {
        const img = document.createElement("img");
        img.alt = "";
        img.loading = "lazy";
        img.src = thumbURL;
        img.addEventListener("error", () => img.remove());
        link.append(img);
      }

      const body = document.createElement("span");
      body.className = "ep-body";

      const titleSpan = document.createElement("span");
      titleSpan.className = "ep-title";
      titleSpan.textContent = formatEpisodeLabel(ep);
      body.append(titleSpan);

      const metaParts = [];
      if (ep.duration) metaParts.push(ep.duration);
      if (ep.plot) metaParts.push(ep.plot);
      if (metaParts.length > 0) {
        const metaSpan = document.createElement("span");
        metaSpan.className = "ep-meta";
        metaSpan.textContent = metaParts.join(" • ");
        body.append(metaSpan);
      }

      link.append(body);
      link.addEventListener("click", () => {
        syncSeriesURL(seasonObj.number);
        persistSeasonContext(seasonObj, ep.id);
      });

      li.append(link);
      el.episodes.append(li);
    }

    syncSeriesURL(seasonObj.number);
    announce(`${seasonObj.name}: ${episodes.length} episódio(s).`);

    if (focusMode === "season-change") {
      el.episodesHeading.focus();
      return;
    }

    if (focusMode === "restore") {
      const saved = loadSession(STORAGE.seriesEpisodes);
      if (
        saved &&
        saved.playlistId === state.playlistId &&
        saved.seriesId === state.seriesId &&
        String(saved.season) === String(seasonObj.number) &&
        saved.lastEpisodeId
      ) {
        const links = el.episodes.querySelectorAll("a.result-link");
        for (const link of links) {
          if (link.dataset.episodeId === saved.lastEpisodeId) {
            link.focus();
            return;
          }
        }
      }
    }
    el.seriesTitle.focus();
  }

  function showErrorState(heading, message) {
    el.seriesSection.hidden = true;
    el.noSeries.hidden = false;
    el.noSeriesHeading.textContent = heading;
    el.noSeriesMsg.textContent = message;
    announce(message);
    el.noSeriesHeading.focus();
  }

  async function bootstrap() {
    el.backLink.href = safeReturnURL(loadSession(STORAGE.catalogReturn), "index.html");

    const qs = new URLSearchParams(location.search);
    const playlistId = qs.get("playlist") || "";
    const seriesId = qs.get("series") || "";
    const fallbackName = qs.get("name") || "";
    const wantedSeason = qs.get("season") || "";

    if (!playlistId || !seriesId) {
      showErrorState("Nenhuma série selecionada", "Escolha uma série no catálogo para ver suas temporadas e episódios.");
      return;
    }

    state.playlistId = playlistId;
    state.seriesId = seriesId;
    state.seriesName = fallbackName || "Série";

    document.title = `${state.seriesName} — IPTV Web`;
    el.seriesTitle.textContent = state.seriesName;
    el.noSeries.hidden = true;
    el.seriesSection.hidden = false;
    announce(`Carregando episódios de ${state.seriesName}…`);

    try {
      const details = await api(
        `/api/playlists/${encodeURIComponent(playlistId)}/series/${encodeURIComponent(seriesId)}`,
      );
      state.details = details;
      state.seriesName = details.name || fallbackName || "Série";
      document.title = `${state.seriesName} — IPTV Web`;
      el.seriesTitle.textContent = state.seriesName;

      const coverURL = safeImageURL(details.logo);
      if (coverURL) {
        el.seriesCover.src = coverURL;
        el.seriesCover.hidden = false;
        el.seriesCover.addEventListener("error", () => {
          el.seriesCover.hidden = true;
        }, { once: true });
      } else {
        el.seriesCover.hidden = true;
      }

      const metaParts = [];
      if (details.releaseDate) metaParts.push(details.releaseDate);
      if (details.genre) metaParts.push(details.genre);
      if (details.rating) metaParts.push(`Nota ${details.rating}`);
      el.seriesMeta.textContent = metaParts.join(" • ");
      el.seriesMeta.hidden = metaParts.length === 0;

      el.seriesPlot.textContent = details.plot || "";
      el.seriesPlot.hidden = !details.plot;

      const seasons = Array.isArray(details.seasons) ? details.seasons : [];
      if (seasons.length === 0) {
        renderSeason(null, "initial");
        return;
      }

      el.season.replaceChildren(
        ...seasons.map((s) => {
          const count = Array.isArray(s.episodes) ? s.episodes.length : 0;
          return new Option(`${s.name} (${count} episódio(s))`, String(s.number));
        }),
      );
      if (wantedSeason && seasons.some((s) => String(s.number) === wantedSeason)) {
        el.season.value = wantedSeason;
      } else {
        el.season.value = String(seasons[0].number);
      }
      el.seasonBar.hidden = false;

      renderSeason(selectedSeason(), "restore");
    } catch (e) {
      showErrorState("Não foi possível carregar a série", e.message);
    }
  }

  el.season.addEventListener("change", () => {
    renderSeason(selectedSeason(), "season-change");
  });

  bootstrap();
})();
