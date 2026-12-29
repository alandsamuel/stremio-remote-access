import {
  clampSeek,
  episodeTag,
  formatTime,
  formatTrackName,
  groupEpisodesBySeason,
  firstOpenSeason,
  mapApiError,
  parsePairFromHash,
} from './logic.js';

const TOKEN_KEY = 'stremio-remote-token';
const POLL_MS = 1000;
/** A phone that lost its network can wait a minute for an answer. Give up sooner and ask again. */
const STATE_TIMEOUT_MS = 8000;
const KEY_REPEAT_DELAY_MS = 400;
const KEY_REPEAT_MS = 100;

const $ = (id) => document.getElementById(id);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** @typedef {'pair'|'play'|'remote'|'search'|'title'|'episodes'|'streams'|'tracks'} ViewId */

/** Views reached from the tab bar. The others are opened from them and have a back button. */
const TAB_VIEWS = ['play', 'remote', 'search'];

const els = {
  banner: $('banner'),
  bannerText: $('banner-text'),
  btnOpen: $('btn-open'),
  busy: $('busy'),
  screenTitle: $('screen-title'),
  nowPlaying: $('now-playing'),
  nowTitle: $('now-title'),
  connection: $('connection'),
  btnBack: $('btn-back'),
  views: {
    pair: $('view-pair'),
    play: $('view-play'),
    remote: $('view-remote'),
    search: $('view-search'),
    title: $('view-title'),
    episodes: $('view-episodes'),
    streams: $('view-streams'),
    tracks: $('view-tracks'),
  },
  tabs: $('tabs'),
  pairForm: $('pair-form'),
  pairPin: $('pair-pin'),
  pairName: $('pair-name'),
  idleHint: $('idle-hint'),
  playMeta: $('play-meta'),
  timePos: $('time-pos'),
  timeDur: $('time-dur'),
  seekSlider: $('seek-slider'),
  btnPlay: $('btn-play'),
  btnPrev: $('btn-prev'),
  btnNext: $('btn-next'),
  btnBack10: $('btn-back10'),
  btnFwd10: $('btn-fwd10'),
  btnEpisodes: $('btn-episodes'),
  btnStreams: $('btn-streams'),
  btnAudio: $('btn-audio'),
  btnSubs: $('btn-subs'),
  volumeSlider: $('volume-slider'),
  btnVolDown: $('btn-vol-down'),
  btnVolUp: $('btn-vol-up'),
  btnMute: $('btn-mute'),
  btnFullscreen: $('btn-fullscreen'),
  dpad: $('dpad'),
  searchForm: $('search-form'),
  searchText: $('search-text'),
  searchResults: $('search-results'),
  titleDetails: $('title-details'),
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
  els.btnFwd10,
  els.btnEpisodes,
  els.btnStreams,
  els.btnAudio,
  els.btnSubs,
  els.volumeSlider,
  els.btnVolDown,
  els.btnVolUp,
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

/** What each list view shows, and whether more of it is still arriving. */
const jobs = {};
let jobTimer = null;
let jobRunning = false;

/** @type {'audio'|'subtitles'} */
let trackMode = 'audio';
let shownTracks = '';

// --- Messages and views ---

let bannerTimer = null;
/** Whether Stremio runs without remote control, so opening it means restarting it. */
let restartNeeded = false;
let opening = false;

function showBanner(text, offerOpen = false) {
  if (els.bannerText.textContent !== text) els.bannerText.textContent = text;
  els.btnOpen.textContent = restartNeeded ? 'Restart Stremio' : 'Open Stremio on the PC';
  els.btnOpen.classList.toggle('hidden', !offerOpen);
  els.banner.classList.remove('hidden');
  clearTimeout(bannerTimer);
  bannerTimer = setTimeout(clearBanner, 6000);
}

function clearBanner() {
  clearTimeout(bannerTimer);
  els.banner.classList.add('hidden');
  els.bannerText.textContent = '';
}

function showError(e) {
  if (e.status === 409) restartNeeded = true;
  if (e.status !== 409 && e.status !== 503) {
    showBanner(e.message);
    return;
  }
  if (opening) return;
  showBanner(restartNeeded ? mapApiError(409) : e.message, true);
}

/** Runs a user action and shows its error, if any. */
async function attempt(action) {
  try {
    await action();
  } catch (e) {
    showError(e);
  }
}

function showView(id, push = true) {
  if (TAB_VIEWS.includes(id)) stack.length = 0;
  else if (push && view !== id) stack.push(view);
  view = id;
  for (const [key, el] of Object.entries(els.views)) {
    el.classList.toggle('hidden', key !== id);
  }
  const onPlay = id === 'play';
  els.screenTitle.classList.toggle('hidden', onPlay);
  els.nowPlaying.classList.toggle('hidden', !onPlay);
  els.btnBack.classList.toggle('hidden', id === 'pair' || TAB_VIEWS.includes(id));
  els.tabs.classList.toggle('hidden', id === 'pair');
  const tab = TAB_VIEWS.includes(id) ? id : stack[0];
  for (const btn of els.tabs.children) {
    if (btn.dataset.view === tab) btn.setAttribute('aria-current', 'page');
    else btn.removeAttribute('aria-current');
  }
  els.screenTitle.textContent = {
    pair: 'Stremio Remote',
    play: '',
    remote: 'Navigate Stremio',
    search: 'Search',
    title: 'Details',
    episodes: 'Episodes',
    streams: 'Streams',
    tracks: trackMode === 'audio' ? 'Audio' : 'Subtitles',
  }[id];
  startJobPoll();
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

async function api(path, body, timeoutMs) {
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
      signal: timeoutMs && AbortSignal.timeout(timeoutMs),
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
  showConnection('none');
  pollTimer = setInterval(tickState, POLL_MS);
  tickState();
  startJobPoll();
}

function stopPolling() {
  clearInterval(pollTimer);
  pollTimer = null;
  stopJobPoll();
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
    try {
      lastState = await api('/api/state', undefined, STATE_TIMEOUT_MS);
    } catch (e) {
      // Any answer means the PC is there, so the problem is behind it.
      showConnection(e.status ? 'error' : 'none');
      throw e;
    }
    showConnection('ok');
    restartNeeded = false;
    if (!els.btnOpen.classList.contains('hidden')) clearBanner();
    renderState(lastState);
    if (view === 'tracks') renderTracks();
    refreshEpisodeNav(lastState.videoId);
  });
}

const CONNECTION_LABELS = { ok: 'Connected', none: 'No connection', error: 'Stremio has a problem' };

/** @param {'ok'|'none'|'error'} status */
function showConnection(status) {
  els.connection.dataset.status = status;
  els.connection.setAttribute('aria-label', CONNECTION_LABELS[status]);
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
  els.nowTitle.textContent = state.title || (state.active ? 'Playing' : 'Nothing playing');
  const status = state.buffering ? 'Buffering…' : state.active ? '' : 'Idle';
  els.playMeta.textContent = [episodeTag(state.season, state.episode), status]
    .filter(Boolean)
    .join(' · ');

  els.idleHint.classList.toggle('hidden', state.active);
  for (const control of playerControls) control.disabled = !state.active;
  // A trailer has no episodes, and no other streams to choose from.
  els.btnEpisodes.disabled = els.btnStreams.disabled = !state.videoId;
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
  const showPlay = state.paused || !state.active;
  els.btnPlay.textContent = showPlay ? '▶\uFE0E' : '⏸\uFE0E';
  els.btnPlay.setAttribute('aria-label', showPlay ? 'Play' : 'Pause');
}

function showSeekPosition(seconds) {
  els.timePos.textContent = formatTime(seconds);
  els.seekSlider.setAttribute('aria-valuetext', formatTime(seconds));
}

// --- Lists that arrive in parts ---

/** Opens a view with fetched data and keeps asking while the data says it is still loading. */
async function openList(id, fetchData, render) {
  const job = { fetchData, render, shown: '', loading: true };
  jobs[id] = job;
  await runJob(id, job);
  if (jobs[id] === job) showView(id);
}

async function runJob(id, job) {
  const data = await job.fetchData();
  if (jobs[id] !== job) return;
  job.loading = Boolean(data.loading);
  // Redrawing unchanged data would lose a tap that is in progress.
  const text = JSON.stringify(data);
  if (text === job.shown) return;
  job.shown = text;
  job.render(data);
}

function startJobPoll() {
  stopJobPoll();
  if (jobs[view]?.loading && !document.hidden) jobTimer = setInterval(tickJob, POLL_MS);
}

function stopJobPoll() {
  clearInterval(jobTimer);
  jobTimer = null;
}

async function tickJob() {
  if (jobRunning) return;
  const id = view;
  const job = jobs[id];
  if (!job?.loading) {
    stopJobPoll();
    return;
  }
  jobRunning = true;
  await attempt(() => runJob(id, job));
  jobRunning = false;
}

// --- Navigating Stremio ---

let lastPress = Promise.resolve();

/** Sends keys one after another, so quick taps arrive in order. */
function press(key) {
  lastPress = lastPress.then(() => attempt(() => api('/api/key', { key })));
  return lastPress;
}

/** A held arrow repeats, like a key on a real keyboard. */
function bindKey(btn) {
  const { key } = btn.dataset;
  let hold = 0;
  const release = () => {
    hold = 0;
  };
  btn.addEventListener('pointerdown', async (event) => {
    if (event.button !== 0) return;
    const thisHold = event.timeStamp;
    hold = thisHold;
    await press(key);
    if (!('repeat' in btn.dataset)) return;
    await sleep(KEY_REPEAT_DELAY_MS);
    while (hold === thisHold && !document.hidden) {
      await press(key);
      await sleep(KEY_REPEAT_MS);
    }
  });
  for (const type of ['pointerup', 'pointercancel', 'pointerleave']) btn.addEventListener(type, release);
  btn.addEventListener('contextmenu', (event) => event.preventDefault());
  // Keyboards and screen readers click without a pointer.
  btn.addEventListener('click', (event) => {
    if (event.detail === 0) press(key);
  });
}

// --- Search ---

const search = (query) =>
  openList('search', () => api(`/api/search?${new URLSearchParams({ q: query })}`), renderResults);

function renderResults({ loading, groups }) {
  const blocks = groups.filter((group) => group.items.length).map((group) => {
    const block = element('section', 'result-group');
    block.append(
      element('h2', 'addon-name', `${group.name} · ${group.type} · ${group.addon}`),
      ...group.items.map(resultButton),
    );
    return block;
  });
  const failed = groups.filter((group) => group.status === 'error').length;
  if (loading) blocks.unshift(element('p', 'addon-status', 'Searching…'));
  else if (!blocks.length) blocks.push(element('p', 'addon-status', 'Nothing found.'));
  if (failed) blocks.push(element('p', 'addon-status', `${failed} addon ${failed === 1 ? 'catalog' : 'catalogs'} did not answer.`));
  els.searchResults.replaceChildren(...blocks);
}

function resultButton(item) {
  const btn = button('result-btn', () => attempt(() => openTitle(item)));
  const text = element('span', 'result-text');
  text.append(element('span', 'result-name', item.name || item.id), element('span', 'result-year', item.year));
  btn.append(poster(item.poster), text);
  return btn;
}

function poster(url) {
  if (!url) return element('span', 'poster');
  const img = element('img', 'poster');
  img.alt = '';
  img.loading = 'lazy';
  img.addEventListener('error', () => img.replaceWith(poster('')));
  img.src = url;
  return img;
}

const openTitle = ({ type, id }) =>
  openList('title', () => api(`/api/title?${new URLSearchParams({ type, id })}`), (title) =>
    renderTitle({ type, id }, title),
  );

function renderTitle(ref, title) {
  if (title.loading) {
    els.titleDetails.replaceChildren(element('p', 'addon-status', 'Loading…'));
    return;
  }
  const head = element('div', 'title-head');
  const text = element('div', 'result-text');
  text.append(element('h2', 'title-name', title.name), element('p', 'result-year', title.year));
  head.append(poster(title.poster), text);
  const chooseStream = (videoId) => attempt(() => openStreams(videoId, ref));
  const parts = [head, element('p', 'hint', title.description)];
  if (title.videoId) {
    const play = button('primary-btn', () => chooseStream(title.videoId));
    play.textContent = 'Choose a stream';
    parts.push(play);
  }
  if (title.hasTrailer) {
    const trailer = button('chip-btn trailer-btn', () => playTrailer(ref));
    trailer.textContent = 'Play trailer';
    parts.push(trailer);
  }
  parts.push(...seasonBlocks(title.episodes, chooseStream));
  if (parts.length === 2) parts.push(element('p', 'addon-status', 'Nothing to play here.'));
  els.titleDetails.replaceChildren(...parts);
}

// --- Opening Stremio on the PC ---

const OPEN_TRIES = 20;

/** The first tap never interrupts anything: if a restart is needed, the PC says so and the button offers it. */
const openStremio = () =>
  whileStarting(async () => {
    opening = true;
    try {
      await api('/api/open', { restart: restartNeeded });
      await stremioReady();
    } finally {
      opening = false;
    }
  });

/** Waits for Stremio's page, which loads for a few seconds after the window opens. */
async function stremioReady() {
  for (let tries = 1; ; tries++) {
    try {
      await api('/api/state');
      return;
    } catch (e) {
      if (e.status !== 503 || tries === OPEN_TRIES) throw e;
    }
    await sleep(POLL_MS);
  }
}

els.btnOpen.addEventListener('click', openStremio);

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
  els.titleDetails.inert = value;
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

const playStream = (title, videoId, streamKey) =>
  whileStarting(async () => finishStart(await api('/api/play', { title, videoId, streamKey })));

const playTrailer = ({ type, id }) =>
  whileStarting(async () => finishStart(await api('/api/trailer', { type, id })));

const step = (delta) => whileStarting(async () => finishStart(await api('/api/step', { delta })));

// --- Episodes ---

async function openEpisodes() {
  const { episodes } = await api('/api/episodes');
  els.episodeGroups.replaceChildren(
    ...(episodes.length
      ? seasonBlocks(episodes, playEpisode)
      : [element('p', 'hint', 'No episode list for this title.')]),
  );
  showView('episodes');
  els.episodeGroups.querySelector('.current')?.scrollIntoView({ block: 'center' });
}

function seasonBlocks(episodes, onPick) {
  const groups = groupEpisodesBySeason(episodes);
  const open = firstOpenSeason(groups);
  return groups.map((group) => {
    const block = element('details', 'season-block');
    block.open = group === open;
    block.append(
      element('summary', 'season-title', group.title),
      ...group.episodes.map((ep) => episodeButton(ep, onPick)),
    );
    return block;
  });
}

function episodeButton(ep, onPick) {
  const btn = button('episode-btn', () => onPick(ep.id));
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

/** title is empty for the playing title. */
const openStreams = (videoId, title) => {
  els.streamAddons.replaceChildren(); // dropdowns opened for the previous video must not carry over
  return openList(
    'streams',
    () => api(`/api/streams?${new URLSearchParams({ ...title, video: videoId })}`),
    (list) => renderStreams(list, title),
  );
};

function renderStreams({ videoId, loading, addons }, title) {
  const play = (key) => playStream(title, videoId, key);
  const blocks = (addons ?? []).map((addon, index) =>
    addon.streams?.length
      ? streamDropdown(addon, index, play)
      : element('p', 'addon-status', `${addon.addon}: ${NO_STREAMS[addon.status]}`),
  );
  if (loading) blocks.unshift(element('p', 'addon-status', 'Loading streams from addons…'));
  else if (!blocks.length) blocks.push(element('p', 'addon-status', 'No addon offers streams for this video.'));
  els.streamAddons.replaceChildren(...blocks);
}

const NO_STREAMS = { loading: 'loading…', error: 'failed', ready: 'no streams' };

/** One addon's streams, closed unless it holds the stream the user most likely wants. */
function streamDropdown(addon, index, play) {
  const id = `addon-${index}`;
  const shown = $(id);
  const block = element('details', 'addon-block');
  block.id = id;
  block.name = 'stream-addon'; // the browser keeps only one of a name open
  block.open = shown ? shown.open : addon.streams.some((s) => s.continues || s.lastUsed);
  const summary = element('summary', 'addon-summary', addon.addon);
  summary.append(element('span', 'addon-count', String(addon.streams.length)));
  block.append(summary, ...addon.streams.map((stream) => streamButton(stream, play)));
  return block;
}

function streamButton(stream, play) {
  const btn = button('stream-btn', () => play(stream.key));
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

/** Moves the slider, which stays within its limits, so quick taps add up without waiting for the PC. */
const changeVolume = (delta) => () => {
  els.volumeSlider.value = String(Number(els.volumeSlider.value) + delta);
  els.volumeSlider.dispatchEvent(new Event('change'));
};

els.btnBack.addEventListener('click', () => showView(stack.pop() ?? 'play', false));
els.btnPlay.addEventListener('click', withState((s) => send('pause', !s.paused)));
els.btnMute.addEventListener('click', withState((s) => send('mute', !s.muted)));
els.btnFullscreen.addEventListener('click', withState((s) => send('fullscreen', !s.fullscreen)));
els.btnBack10.addEventListener('click', skip(-10));
els.btnFwd10.addEventListener('click', skip(10));
els.btnVolDown.addEventListener('click', changeVolume(-5));
els.btnVolUp.addEventListener('click', changeVolume(5));
els.btnPrev.addEventListener('click', () => step(-1));
els.btnNext.addEventListener('click', () => step(1));
els.btnEpisodes.addEventListener('click', () => attempt(openEpisodes));
els.btnStreams.addEventListener('click', withState((s) => attempt(() => openStreams(s.videoId))));
els.btnAudio.addEventListener('click', () => openTracks('audio'));
els.btnSubs.addEventListener('click', () => openTracks('subtitles'));

for (const btn of els.tabs.children) btn.addEventListener('click', () => showView(btn.dataset.view));
for (const btn of els.dpad.querySelectorAll('button')) bindKey(btn);
els.searchForm.addEventListener('submit', (event) => {
  event.preventDefault();
  els.searchText.blur(); // closes the on-screen keyboard
  els.searchResults.replaceChildren(element('p', 'addon-status', 'Searching…'));
  attempt(() => search(els.searchText.value));
});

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
