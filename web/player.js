"use strict";

(function initPlayer() {
  const { $, STORAGE, announce, api, remember, recall, saveSession, loadSession, safeReturnURL } = window.IPTV;

  const el = {
    backLink: $("back-link"),
    noMedia: $("no-media"),
    playerSection: $("player-section"),
    mediaTitle: $("media-title"),
    nowPlaying: $("now-playing"),
    tvTarget: $("tv-target"),
    noTvsHint: $("no-tvs-hint"),
    webPanel: $("web-player-panel"),
    video: $("video"),
    webReloadBtn: $("web-reload-btn"),
    tvPanel: $("tv-player-panel"),
    tvName: $("tv-name"),
    tvStateText: $("tv-state-text"),
    tvPauseBtn: $("tv-pause-btn"),
    tvResumeBtn: $("tv-resume-btn"),
    tvStopBtn: $("tv-stop-btn"),
    tvVolDownBtn: $("tv-vol-down-btn"),
    tvVolUpBtn: $("tv-vol-up-btn"),
    tvMuteBtn: $("tv-mute-btn"),
    tvStatusBtn: $("tv-status-btn"),
    tvReplayBtn: $("tv-replay-btn"),
    episodeNav: $("episode-nav"),
    prevEpLink: $("prev-ep-link"),
    nextEpLink: $("next-ep-link"),
  };

  const TV_STATES = {
    PLAYING: "Reproduzindo",
    PAUSED_PLAYBACK: "Pausado",
    STOPPED: "Parado",
    TRANSITIONING: "Carregando",
    NO_MEDIA_PRESENT: "Sem mídia",
  };

  const state = {
    item: null,
    tvs: [],
    hls: null,
    activeTvId: null,
    tvMuted: false,
    playSeq: 0,
  };

  function selectedTV() {
    return state.tvs.find((t) => t.id === el.tvTarget.value) || null;
  }

  function updateTargetMode() {
    const tv = selectedTV();
    const isTV = Boolean(tv);
    el.webPanel.hidden = isTV;
    el.tvPanel.hidden = !isTV;
    el.noTvsHint.hidden = state.tvs.length > 0;
    el.tvMuteBtn.setAttribute("aria-pressed", state.tvMuted ? "true" : "false");
    if (tv) {
      el.tvName.textContent = `${tv.name} (${tv.host})`;
    }
  }

  function stopLocalPlayer() {
    el.video.onerror = null; // clearing src must not look like a playback error
    if (state.hls) {
      state.hls.destroy();
      state.hls = null;
    }
    el.video.pause();
    el.video.removeAttribute("src");
    el.video.load();
  }

  function showFailure(msg) {
    el.nowPlaying.textContent = msg;
    announce(msg);
  }

  async function explainFailure(url, name, seq) {
    if (seq !== state.playSeq) return;
    let status = 0;
    try {
      status = (await fetch(url, { headers: { Range: "bytes=0-0" } })).status;
    } catch { /* network error: treated as unknown below */ }
    if (seq !== state.playSeq) return;
    if (status === 401 || status === 403) {
      showFailure(`O provedor recusou ${name} (código ${status}). Pode ser limite de conexões da conta ou conteúdo indisponível. Tente outro ou aguarde um minuto.`);
    } else if (status === 404) {
      showFailure(`${name} não existe mais no provedor (código 404).`);
    } else if (status >= 500 || status === 0) {
      showFailure(`O provedor não respondeu para ${name}. Tente de novo em instantes.`);
    } else {
      showFailure(`O navegador não conseguiu reproduzir ${name}. O formato (por exemplo HEVC ou áudio AC3) pode não ser aceito.`);
    }
  }

  function attach(stream, name, seq) {
    const video = el.video;
    if (stream.hls && window.Hls && Hls.isSupported()) {
      const hls = new Hls({
        lowLatencyMode: false,
        maxBufferLength: 40,
        backBufferLength: 30,
        manifestLoadingMaxRetry: 4,
        levelLoadingMaxRetry: 4,
        fragLoadingMaxRetry: 6,
      });
      state.hls = hls;
      let netRetries = 0;
      let mediaRetries = 0;
      let reconnecting = false;
      let retryTimer = null;
      const retryBackoffMs = [1000, 2000, 3000, 5000, 8000, 10000];

      const resumePlayback = (recovered) => {
        if (state.hls !== hls || seq !== state.playSeq) return;
        video.play().then(() => {
          if (recovered) announce(`Reconectado a ${name}.`);
        }).catch(() => {});
      };

      hls.on(Hls.Events.MANIFEST_PARSED, () => {
        if (state.hls !== hls || seq !== state.playSeq) return;
        if (reconnecting) {
          hls.startLoad(-1);
          resumePlayback(false);
        }
      });

      hls.on(Hls.Events.FRAG_LOADED, () => {
        netRetries = 0;
        mediaRetries = 0;
      });

      hls.on(Hls.Events.FRAG_BUFFERED, () => {
        if (reconnecting) {
          reconnecting = false;
          resumePlayback(true);
        }
      });

      hls.on(Hls.Events.ERROR, (_e, data) => {
        if (!data.fatal || state.hls !== hls || seq !== state.playSeq) return;
        const code = data.response && data.response.code;
        if (code === 401 || code === 403) {
          showFailure(`O provedor recusou ${name} (código ${code}). Pode ser limite de conexões da conta. Aguarde um minuto e tente de novo.`);
          hls.destroy();
          state.hls = null;
        } else if (data.type === Hls.ErrorTypes.NETWORK_ERROR && netRetries < retryBackoffMs.length) {
          const delay = retryBackoffMs[netRetries];
          netRetries += 1;
          reconnecting = true;
          if (netRetries === 1 || netRetries === 3 || netRetries === retryBackoffMs.length) {
            announce(`Conexão instável com ${name}. Reconectando (${netRetries} de ${retryBackoffMs.length}).`);
          }
          const reloadManifest = code === 404 || code === 410 || netRetries >= 2;
          clearTimeout(retryTimer);
          retryTimer = setTimeout(() => {
            if (state.hls !== hls || seq !== state.playSeq) return;
            if (reloadManifest) {
              hls.stopLoad();
              hls.loadSource(stream.url);
            } else {
              hls.startLoad(-1);
              resumePlayback(false);
            }
          }, delay);
        } else if (data.type === Hls.ErrorTypes.MEDIA_ERROR && mediaRetries < 3) {
          mediaRetries += 1;
          reconnecting = true;
          hls.recoverMediaError();
          resumePlayback(false);
        } else {
          showFailure(`Não foi possível reproduzir ${name}. O provedor pode estar fora do ar ou o formato não é aceito.`);
          hls.destroy();
          state.hls = null;
        }
      });

      hls.loadSource(stream.url);
      hls.attachMedia(video);
    } else {
      video.src = stream.url; // movies, or Safari's native HLS
      video.onerror = () => explainFailure(stream.url, name, seq);
    }
    video.play()
      .then(() => { if (seq === state.playSeq) announce(`Tocando ${name}.`); })
      .catch(() => { if (seq === state.playSeq) announce(`${name} pronto. Use o botão de reproduzir.`); });
  }

  async function playInBrowser(item, seq) {
    stopLocalPlayer();
    el.nowPlaying.textContent = `Carregando ${item.name} no navegador…`;
    announce(`Abrindo ${item.name}…`);
    try {
      const stream = await api(`/api/playlists/${encodeURIComponent(item.playlistId)}/play`, {
        method: "POST",
        body: JSON.stringify({ kind: item.kind, item: item.id }),
      });
      if (seq !== state.playSeq) return;
      el.nowPlaying.textContent = `Reproduzindo neste navegador: ${item.name}`;
      attach(stream, item.name, seq);
      el.video.focus();
    } catch (e) {
      if (seq !== state.playSeq) return;
      showFailure(e.message);
    }
  }

  async function stopTVSilently(tvId) {
    if (!tvId) return;
    try {
      await api(`/api/tvs/${tvId}/stop`, { method: "POST" });
    } catch { /* best-effort stop to free provider connection slot */ }
  }

  async function castToTV(tv, item, seq) {
    stopLocalPlayer();
    el.nowPlaying.textContent = `Enviando ${item.name} para ${tv.name}…`;
    el.tvStateText.textContent = "Enviando para a TV…";
    announce(`Enviando ${item.name} para ${tv.name}…`);
    try {
      await api(`/api/tvs/${tv.id}/play`, {
        method: "POST",
        body: JSON.stringify({
          playlistId: item.playlistId,
          kind: item.kind,
          item: item.id,
          title: item.name,
        }),
      });
      if (seq !== state.playSeq) return;
      state.activeTvId = tv.id;
      el.nowPlaying.textContent = `Reproduzindo na TV ${tv.name}: ${item.name}`;
      el.tvStateText.textContent = "Reprodução enviada para a TV.";
      updateTargetMode();
      announce(`Tocando ${item.name} na TV ${tv.name}.`);
      el.tvPauseBtn.focus();
    } catch (e) {
      if (seq !== state.playSeq) return;
      state.activeTvId = null;
      el.tvStateText.textContent = "Falha ao enviar para a TV.";
      showFailure(`Não foi possível enviar ${item.name} para ${tv.name}: ${e.message}`);
    }
  }

  async function startForSelectedTarget(stopPreviousTvId) {
    if (!state.item) return;
    const seq = ++state.playSeq;
    const tv = selectedTV();
    updateTargetMode();

    if (stopPreviousTvId && (!tv || tv.id !== stopPreviousTvId)) {
      await stopTVSilently(stopPreviousTvId);
      if (seq !== state.playSeq) return;
    }

    if (tv) {
      await castToTV(tv, state.item, seq);
    } else {
      state.activeTvId = null;
      await playInBrowser(state.item, seq);
    }
  }

  async function loadTVs() {
    try {
      state.tvs = await api("/api/tvs");
    } catch {
      state.tvs = [];
    }
    const saved = recall(STORAGE.tvTarget) || "";
    el.tvTarget.replaceChildren(
      new Option("Este navegador", ""),
      ...state.tvs.map((t) => new Option(`${t.name} (${t.host})`, t.id)),
    );
    if (saved && state.tvs.some((t) => t.id === saved)) {
      el.tvTarget.value = saved;
    } else {
      el.tvTarget.value = "";
    }
    updateTargetMode();
  }

  // ---- Events ----

  el.tvTarget.addEventListener("change", async () => {
    const prevTvId = state.activeTvId;
    remember(STORAGE.tvTarget, el.tvTarget.value);
    state.tvMuted = false;
    await startForSelectedTarget(prevTvId);
  });

  el.webReloadBtn.addEventListener("click", async () => {
    if (!state.item || selectedTV()) return;
    const seq = ++state.playSeq;
    await playInBrowser(state.item, seq);
  });

  el.tvPauseBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv) return;
    try {
      await api(`/api/tvs/${tv.id}/pause`, { method: "POST" });
      el.tvStateText.textContent = "Estado: Pausado.";
      announce(`Reprodução pausada na TV ${tv.name}.`);
    } catch (e) { announce(e.message); }
  });

  el.tvResumeBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv) return;
    try {
      await api(`/api/tvs/${tv.id}/resume`, { method: "POST" });
      el.tvStateText.textContent = "Estado: Reproduzindo.";
      announce(`Reprodução retomada na TV ${tv.name}.`);
    } catch (e) { announce(e.message); }
  });

  el.tvStopBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv) return;
    try {
      await api(`/api/tvs/${tv.id}/stop`, { method: "POST" });
      state.activeTvId = null;
      el.nowPlaying.textContent = `Parado na TV ${tv.name}.`;
      el.tvStateText.textContent = "Estado: Parado.";
      announce(`Reprodução parada na TV ${tv.name}.`);
    } catch (e) { announce(e.message); }
  });

  async function stepVolume(delta) {
    const tv = selectedTV();
    if (!tv) return;
    try {
      const res = await api(`/api/tvs/${tv.id}/volume`, {
        method: "POST",
        body: JSON.stringify({ delta }),
      });
      el.tvStateText.textContent = `Volume: ${res.volume}%.`;
      announce(`Volume da TV ${tv.name}: ${res.volume}%.`);
    } catch (e) { announce(e.message); }
  }

  el.tvVolDownBtn.addEventListener("click", () => stepVolume(-5));
  el.tvVolUpBtn.addEventListener("click", () => stepVolume(5));

  el.tvMuteBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv) return;
    const next = !state.tvMuted;
    try {
      await api(`/api/tvs/${tv.id}/mute`, {
        method: "POST",
        body: JSON.stringify({ muted: next }),
      });
      state.tvMuted = next;
      updateTargetMode();
      el.tvStateText.textContent = next ? "Som: Mudo." : "Som: Ativado.";
      announce(next ? `TV ${tv.name} no mudo.` : `Som da TV ${tv.name} ativado.`);
    } catch (e) { announce(e.message); }
  });

  el.tvStatusBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv) return;
    try {
      const st = await api(`/api/tvs/${tv.id}/status`);
      state.tvMuted = Boolean(st.muted);
      updateTargetMode();
      const label = TV_STATES[st.state] || st.state || "Desconhecido";
      const muteTxt = st.muted ? ", mudo" : "";
      const summary = `${label}, volume ${st.volume}%${muteTxt}.`;
      el.tvStateText.textContent = `Estado: ${summary}`;
      announce(`TV ${tv.name}: ${summary}`);
    } catch (e) { announce(e.message); }
  });

  el.tvReplayBtn.addEventListener("click", async () => {
    const tv = selectedTV();
    if (!tv || !state.item) return;
    const seq = ++state.playSeq;
    await castToTV(tv, state.item, seq);
  });

  window.addEventListener("pagehide", () => {
    // Only stop the local browser stream; TV playback keeps running independently.
    stopLocalPlayer();
  });

  // ---- Init ----

  function buildEpisodePlayerURL(playlistId, seriesId, season, ep) {
    const qs = new URLSearchParams({
      playlist: playlistId,
      kind: "series",
      item: ep.id,
      name: ep.name,
      series: seriesId,
      season: String(season),
    });
    return `player.html?${qs.toString()}`;
  }

  function setupSeriesNavigation(playlistId, seriesId, season, currentEpId) {
    const fallbackSeriesQS = new URLSearchParams({ playlist: playlistId, series: seriesId });
    if (season !== "") fallbackSeriesQS.set("season", season);
    const fallbackHref = `series.html?${fallbackSeriesQS.toString()}`;

    const savedReturn = safeReturnURL(loadSession(STORAGE.seriesReturn), "series.html");
    let backHref = fallbackHref;
    if (savedReturn.startsWith("series.html?")) {
      const rqs = new URLSearchParams(savedReturn.slice("series.html?".length));
      if (rqs.get("playlist") === playlistId && rqs.get("series") === seriesId) {
        backHref = savedReturn;
      }
    }
    el.backLink.href = backHref;
    el.backLink.textContent = "Voltar aos episódios";

    const ctx = loadSession(STORAGE.seriesEpisodes);
    if (
      !ctx ||
      ctx.playlistId !== playlistId ||
      ctx.seriesId !== seriesId ||
      (season !== "" && String(ctx.season) !== String(season)) ||
      !Array.isArray(ctx.episodes)
    ) {
      el.episodeNav.hidden = true;
      return;
    }

    const idx = ctx.episodes.findIndex((e) => e && e.id === currentEpId);
    if (idx < 0) {
      el.episodeNav.hidden = true;
      return;
    }

    // Keep lastEpisodeId synced so returning to series.html focuses the last watched episode.
    saveSession(STORAGE.seriesEpisodes, { ...ctx, lastEpisodeId: currentEpId });

    const prev = idx > 0 ? ctx.episodes[idx - 1] : null;
    const next = idx < ctx.episodes.length - 1 ? ctx.episodes[idx + 1] : null;
    const effectiveSeason = season !== "" ? season : ctx.season;

    if (prev && prev.id) {
      el.prevEpLink.href = buildEpisodePlayerURL(playlistId, seriesId, effectiveSeason, prev);
      el.prevEpLink.setAttribute("aria-label", `Episódio anterior: ${prev.label || prev.name}`);
      el.prevEpLink.hidden = false;
      el.prevEpLink.addEventListener("click", () => {
        saveSession(STORAGE.seriesEpisodes, { ...ctx, lastEpisodeId: prev.id });
      });
    } else {
      el.prevEpLink.hidden = true;
    }

    if (next && next.id) {
      el.nextEpLink.href = buildEpisodePlayerURL(playlistId, seriesId, effectiveSeason, next);
      el.nextEpLink.setAttribute("aria-label", `Próximo episódio: ${next.label || next.name}`);
      el.nextEpLink.hidden = false;
      el.nextEpLink.addEventListener("click", () => {
        saveSession(STORAGE.seriesEpisodes, { ...ctx, lastEpisodeId: next.id });
      });
    } else {
      el.nextEpLink.hidden = true;
    }

    el.episodeNav.hidden = !prev && !next;
  }

  async function bootstrap() {
    el.backLink.href = safeReturnURL(loadSession(STORAGE.catalogReturn), "index.html");

    const qs = new URLSearchParams(location.search);
    const playlistId = qs.get("playlist");
    const kind = qs.get("kind");
    const id = qs.get("item");
    const name = qs.get("name") || "Conteúdo";
    const seriesId = qs.get("series") || "";
    const season = qs.get("season") || "";

    if (!playlistId || !kind || !id) {
      el.noMedia.hidden = false;
      el.playerSection.hidden = true;
      announce("Nenhum conteúdo selecionado. Volte ao catálogo.");
      return;
    }

    if (kind === "series" && seriesId) {
      setupSeriesNavigation(playlistId, seriesId, season, id);
    }

    state.item = { playlistId, kind, id, name };
    document.title = `${name} — IPTV Web`;
    el.mediaTitle.textContent = name;
    el.noMedia.hidden = true;
    el.playerSection.hidden = false;

    await loadTVs();
    await startForSelectedTarget(null);
  }

  bootstrap();
})();
