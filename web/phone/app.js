import {
  clampSeek,
  episodeTag,
  formatTime,
  formatTrackName,
  groupEpisodesBySeason,
  mapApiError,
  parsePairFromHash,
} from './logic.js';

const TOKEN_KEY = 'stremio-remote-token';
const POLL_MS = 1000;

const $ = (id) => document.getElementById(id);

/** @typedef {'pair'|'play'|'episodes'|'streams'|'tracks'} ViewId */

const els = {
  banner: $('banner'),
  busy: $('busy'),
  screenTitle: $('screen-title'),
  nowTitle: $('now-title'),
  btnBack: $('btn-back'),
  views: {
    pair: $('view-pair'),
    play: $('view-play'),
    episodes: $('view-episodes'),
    streams: $('view-streams'),
    tracks: $('view-tracks'),
  },
  pairForm: $('pair-form'),
  pairPin: $('pair-pin'),
  pairName: $('pair-name'),
  playMeta: $('play-meta'),
  timePos: $('time-pos'),
  timeDur: $('time-dur'),
  seekSlider: $('seek-slider'),
  btnPlay: $('btn-play'),
  btnPrev: $('btn-prev'),
  btnNext: $('btn-next'),
  btnBack10: $('btn-back10'),
  btnFwd30: $('btn-fwd30'),
  btnEpisodes: $('btn-episodes'),
  btnStreams: $('btn-streams'),
  btnAudio: $('btn-audio'),
  btnSubs: $('btn-subs'),
  volumeSlider: $('volume-slider'),
  btnMute: $('btn-mute'),
  btnFullscreen: $('btn-fullscreen'),
  episodeGroups: $('episode-groups'),
  streamAddons: $('stream-addons'),
  tracksHint: $('tracks-hint'),
  trackList: $('track-list'),
};

/** Controls that do nothing while no video is open. */
const playerControls = [
  els.seekSlider,
  els.btnPlay,
  els.btnBack10,
  els.btnFwd30,
  els.btnEpisodes,
  els.btnStreams,
  els.btnAudio,
  els.btnSubs,
  els.volumeSlider,
  els.btnMute,
];

let token = localStorage.getItem(TOKEN_KEY);
/** @type {ViewId} */
let view = 'pair';
/** @type {ViewId[]} */
const stack = [];
let lastState = null;
let pollTimer = null;
let statePoll = null;

let busy = false;
let nav = { hasPrev: false, hasNext: false };
let navVideoId = null;
let navLoading = false;

let streamList = null;
let streamsVideoId = '';
let streamPollTimer = null;
let streamsLoading = false;

/** @type {'audio'|'subtitles'} */
let trackMode = 'audio';
let shownTracks = '';

// --- Messages and views ---

let bannerTimer = null;

function showBanner(text) {
  if (els.banner.textContent !== text) els.banner.textContent = text;
  els.banner.classList.remove('hidden');
  clearTimeout(bannerTimer);
  bannerTimer = setTimeout(clearBanner, 6000);
}

function clearBanner() {
  clearTimeout(bannerTimer);
  els.banner.classList.add('hidden');
  els.banner.textContent = '';
}

/** Runs a user action and shows its error, if any. */
async function attempt(action) {
  try {
    await action();
  } catch (e) {
    showBanner(e.message);
  }
}

function showView(id, push = true) {
  if (id === 'play') stack.length = 0;
  else if (push && view !== id) stack.push(view);
  view = id;
  for (const [key, el] of Object.entries(els.views)) {
    el.classList.toggle('hidden', key !== id);
  }
  const onPlay = id === 'play';
  els.screenTitle.classList.toggle('hidden', onPlay);
  els.nowTitle.classList.toggle('hidden', !onPlay);
  els.btnBack.classList.toggle('hidden', id === 'pair' || onPlay);
  els.screenTitle.textContent = {
    pair: 'Stremio Remote',
    play: '',
    episodes: 'Episodes',
    streams: 'Streams',
    tracks: trackMode === 'audio' ? 'Audio' : 'Subtitles',
  }[id];
  startStreamPoll();
}

function goPair() {
  setToken(null);
  stopPolling();
  stack.length = 0;
  showView('pair', false);
}

function element(tag, className, text = '') {
  const el = document.createElement(tag);
  el.className = className;
  el.textContent = text;
  return el;
}

function button(className, onClick) {
  const btn = element('button', className);
  btn.type = 'button';
  btn.addEventListener('click', onClick);
  return btn;
}

// --- Server ---

function setToken(value) {
  token = value;
  if (value) localStorage.setItem(TOKEN_KEY, value);
  else localStorage.removeItem(TOKEN_KEY);
}

function apiError(status, message) {
  return Object.assign(new Error(message), { status });
}

async function api(path, body) {
  const sentToken = token;
  const headers = {};
  if (sentToken) headers.Authorization = `Bearer ${sentToken}`;
  if (body) headers['Content-Type'] = 'application/json';
  let res;
  try {
    res = await fetch(path, {
      method: body ? 'POST' : 'GET',
      headers,
      body: body && JSON.stringify(body),
    });
  } catch {
    throw apiError(0, 'PC is not reachable. Is Stremio Remote running, and is this phone on the same network?');
  }
  if (res.status === 401) {
    // A wrong pairing code says nothing about the token this phone already has.
    if (path === '/api/pair') throw apiError(401, 'Wrong or expired code. Get a new one on the PC.');
    if (token === sentToken) goPair();
  }
  const data = await res.json().catch(() => null);
  if (!res.ok) throw apiError(res.status, mapApiError(res.status, data?.error));
  return data;
}

const command = (name, value) => api('/api/command', { name, value });

// --- State polling ---

function startPolling() {
  if (pollTimer || document.hidden || !token) return;
  pollTimer = setInterval(tickState, POLL_MS);
  tickState();
  startStreamPoll();
}

function stopPolling() {
  clearInterval(pollTimer);
  pollTimer = null;
  stopStreamPoll();
}

/** One request at a time: a slow PC must not collect a queue of polls. */
function tickState() {
  statePoll ??= fetchState().finally(() => {
    statePoll = null;
  });
  return statePoll;
}

/** Reads the state again after a command, skipping an answer from before it. */
async function refreshState() {
  await statePoll;
  await tickState();
}

async function fetchState() {
  if (!token || document.hidden) return;
  await attempt(async () => {
    lastState = await api('/api/state');
    renderState(lastState);
    if (view === 'tracks') renderTracks();
    refreshEpisodeNav(lastState.videoId);
  });
}

/** Asks for previous/next only when the video changed. Temporary errors retry on the next poll. */
async function refreshEpisodeNav(videoId) {
  if (navLoading || videoId === navVideoId) return;
  navLoading = true;
  try {
    nav = videoId ? await api('/api/episodes') : { hasPrev: false, hasNext: false };
    navVideoId = videoId;
  } catch (e) {
    nav = { hasPrev: false, hasNext: false };
    if (e.status === 404) navVideoId = videoId;
  } finally {
    navLoading = false;
    renderNav();
  }
}

function renderNav() {
  els.btnPrev.disabled = busy || !nav.hasPrev;
  els.btnNext.disabled = busy || !nav.hasNext;
}

function renderState(state) {
  els.nowTitle.textContent = state.title || 'Nothing playing';
  const status = state.buffering ? 'Buffering…' : state.active ? '' : 'Idle';
  els.playMeta.textContent = [episodeTag(state.season, state.episode), status]
    .filter(Boolean)
    .join(' · ');

  for (const control of playerControls) control.disabled = !state.active;
  els.seekSlider.disabled = !(state.active && state.duration > 0);
  if (!seekHeld()) {
    els.seekSlider.max = String(Math.max(1, Math.floor(state.duration)));
    els.seekSlider.value = String(state.position);
    els.timeDur.textContent = formatTime(state.duration);
    showSeekPosition(state.position);
  }
  if (!volumeHeld()) els.volumeSlider.value = String(state.volume);

  els.btnMute.setAttribute('aria-pressed', String(state.muted));
  els.btnFullscreen.setAttribute('aria-pressed', String(state.fullscreen));
  // U+FE0E asks for the plain symbol instead of a coloured emoji.
  els.btnPlay.textContent = state.paused ? '▶\uFE0E' : '⏸\uFE0E';
  els.btnPlay.setAttribute('aria-label', state.paused ? 'Play' : 'Pause');
}

function showSeekPosition(seconds) {
  els.timePos.textContent = formatTime(seconds);
  els.seekSlider.setAttribute('aria-valuetext', formatTime(seconds));
}

// --- Starting a video ---

/** Runs one play action at a time and shows that it is in progress. */
async function whileStarting(action) {
  if (busy) return;
  setBusy(true);
  clearBanner();
  await attempt(action);
  setBusy(false);
}

function setBusy(value) {
  busy = value;
  els.busy.classList.toggle('hidden', !value);
  els.episodeGroups.inert = value;
  els.streamAddons.inert = value;
  renderNav();
}

async function finishStart(result) {
  if (result?.outcome === 'needsStream') {
    await openStreams(result.videoId);
    return;
  }
  showView('play');
  await refreshState();
}

const playEpisode = (videoId) =>
  whileStarting(async () => finishStart(await api('/api/play', { videoId })));

const playStream = (videoId, streamKey) =>
  whileStarting(async () => finishStart(await api('/api/play', { videoId, streamKey })));

const step = (delta) => whileStarting(async () => finishStart(await api('/api/step', { delta })));

// --- Episodes ---

async function openEpisodes() {
  renderEpisodes(await api('/api/episodes'));
  showView('episodes');
  els.episodeGroups.querySelector('.current')?.scrollIntoView({ block: 'center' });
}

function renderEpisodes(series) {
  const episodes = series.episodes ?? [];
  if (!episodes.length) {
    els.episodeGroups.replaceChildren(element('p', 'hint', 'No episode list for this title.'));
    return;
  }
  els.episodeGroups.replaceChildren(
    ...groupEpisodesBySeason(episodes).map((group) => {
      const block = element('div', 'season-block');
      block.append(element('h2', 'season-title', group.title), ...group.episodes.map(episodeButton));
      return block;
    }),
  );
}

function episodeButton(ep) {
  const btn = button('episode-btn', () => playEpisode(ep.id));
  btn.disabled = ep.upcoming;
  if (ep.current) {
    btn.classList.add('current');
    btn.setAttribute('aria-current', 'true');
  }
  const notes = [
    episodeTag(ep.season, ep.episode),
    ep.current && 'Playing now',
    ep.watched && 'Watched',
    ep.upcoming && 'Upcoming',
  ];
  btn.append(
    element('span', 'episode-num', notes.filter(Boolean).join(' · ')),
    element('span', 'episode-name', ep.title || ep.id),
  );
  return btn;
}

// --- Streams ---

async function openStreams(videoId) {
  streamsVideoId = videoId;
  streamList = null;
  await loadStreams();
  showView('streams');
}

async function loadStreams() {
  const videoId = streamsVideoId;
  const list = await api(`/api/streams?video=${encodeURIComponent(videoId)}`);
  if (videoId !== streamsVideoId) return;
  // Redrawing an unchanged list would lose a tap that is in progress.
  if (JSON.stringify(list) !== JSON.stringify(streamList)) {
    streamList = list;
    renderStreams();
  }
}

function startStreamPoll() {
  stopStreamPoll();
  if (view === 'streams' && streamList?.loading) {
    streamPollTimer = setInterval(tickStreams, POLL_MS);
  }
}

function stopStreamPoll() {
  clearInterval(streamPollTimer);
  streamPollTimer = null;
}

async function tickStreams() {
  if (streamsLoading) return;
  streamsLoading = true;
  await attempt(loadStreams);
  streamsLoading = false;
  if (!streamList?.loading) stopStreamPoll();
}

function renderStreams() {
  const { videoId, loading, addons } = streamList;
  const blocks = (addons ?? []).map((addon) => {
    const block = element('div', 'addon-block');
    block.append(element('h2', 'addon-name', addon.addon), ...addonContent(videoId, addon));
    return block;
  });
  if (loading) blocks.unshift(element('p', 'addon-status', 'Loading streams from addons…'));
  else if (!blocks.length) blocks.push(element('p', 'addon-status', 'No addon offers streams for this video.'));
  els.streamAddons.replaceChildren(...blocks);
}

function addonContent(videoId, addon) {
  if (addon.status === 'loading') return [element('p', 'addon-status', 'Loading…')];
  if (addon.status === 'error') return [element('p', 'addon-status', 'This addon failed.')];
  if (!addon.streams?.length) return [element('p', 'addon-status', 'No streams.')];
  return addon.streams.map((stream) => streamButton(videoId, stream));
}

function streamButton(videoId, stream) {
  const btn = button('stream-btn', () => playStream(videoId, stream.key));
  const note = stream.continues ? 'Same source as now' : stream.lastUsed ? 'Last used' : '';
  if (note) {
    btn.classList.add('highlight');
    btn.append(element('span', 'stream-note', note));
  }
  btn.append(element('span', 'stream-name', stream.name || 'Stream'));
  if (stream.description) btn.append(element('span', 'stream-desc', stream.description));
  return btn;
}

// --- Audio and subtitles ---

function openTracks(mode) {
  trackMode = mode;
  shownTracks = '';
  els.tracksHint.textContent =
    mode === 'audio' ? 'Audio tracks from the file.' : 'Embedded and addon subtitles.';
  renderTracks();
  showView('tracks');
}

function renderTracks() {
  const tracks = lastState?.[trackMode] ?? [];
  const key = JSON.stringify(tracks);
  if (key === shownTracks) return;
  shownTracks = key;

  const items = tracks.map((track) => {
    const addon = track.addon ? ` · ${track.addon}` : '';
    return trackItem(track.id, formatTrackName(track) + addon, track.selected);
  });
  if (trackMode === 'subtitles') {
    items.unshift(trackItem('', 'Off', !tracks.some((track) => track.selected)));
  } else if (!items.length) {
    items.push(element('li', 'hint', 'No audio tracks reported.'));
  }
  els.trackList.replaceChildren(...items);
}

function trackItem(id, name, selected) {
  const btn = button('track-btn', () => selectTrack(id));
  btn.textContent = name;
  btn.setAttribute('aria-pressed', String(selected));
  const li = element('li', '');
  li.append(btn);
  return li;
}

const selectTrack = (id) => send(trackMode === 'audio' ? 'audio' : 'subtitle', id);

// --- Controls ---

const send = (name, value) =>
  attempt(async () => {
    await command(name, value);
    await refreshState();
  });

/**
 * Sends the slider value when the user lets go, by touch or keyboard.
 * The returned function tells whether polls must leave the slider alone.
 */
function bindSlider(slider, name, onInput) {
  let dragging = false;
  let sending = 0;
  slider.addEventListener('input', () => {
    dragging = true;
    onInput?.(Number(slider.value));
  });
  slider.addEventListener('change', async () => {
    dragging = false;
    sending++;
    await attempt(() => command(name, Number(slider.value)));
    await statePoll;
    sending--;
    await tickState();
  });
  // No change event follows when the thumb ends where it started.
  const release = () => setTimeout(() => (dragging = false), 100);
  slider.addEventListener('pointerup', release);
  slider.addEventListener('pointercancel', release);
  return () => dragging || sending > 0;
}

const seekHeld = bindSlider(els.seekSlider, 'seek', showSeekPosition);
const volumeHeld = bindSlider(els.volumeSlider, 'volume');

/** Click handler that needs the current state. */
const withState = (action) => () => lastState && action(lastState);

const skip = (delta) =>
  withState((s) => send('seek', clampSeek(s.position, s.duration, delta)));

els.btnBack.addEventListener('click', () => showView(stack.pop() ?? 'play', false));
els.btnPlay.addEventListener('click', withState((s) => send('pause', !s.paused)));
els.btnMute.addEventListener('click', withState((s) => send('mute', !s.muted)));
els.btnFullscreen.addEventListener('click', withState((s) => send('fullscreen', !s.fullscreen)));
els.btnBack10.addEventListener('click', skip(-10));
els.btnFwd30.addEventListener('click', skip(30));
els.btnPrev.addEventListener('click', () => step(-1));
els.btnNext.addEventListener('click', () => step(1));
els.btnEpisodes.addEventListener('click', () => attempt(openEpisodes));
els.btnStreams.addEventListener('click', withState((s) => attempt(() => openStreams(s.videoId))));
els.btnAudio.addEventListener('click', () => openTracks('audio'));
els.btnSubs.addEventListener('click', () => openTracks('subtitles'));

document.addEventListener('visibilitychange', () => {
  if (document.hidden) stopPolling();
  else startPolling();
});

// --- Pairing and start ---

async function pair(code) {
  const { token: newToken } = await api('/api/pair', { code, name: els.pairName.value.trim() });
  setToken(newToken);
  clearBanner();
  showView('play');
  startPolling();
}

els.pairForm.addEventListener('submit', (event) => {
  event.preventDefault();
  attempt(() => pair(els.pairPin.value.replace(/\s/g, '')));
});

async function boot() {
  const secret = parsePairFromHash(location.hash);
  if (secret) {
    // The secret works once; keep it out of history and bookmarks.
    history.replaceState(null, '', location.pathname);
    await attempt(() => pair(secret));
  }
  showView(token ? 'play' : 'pair', false);
  startPolling();
}

boot();
