// Run with: node --test internal/playback/page.test.js
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const script = new vm.Script(`(${fs.readFileSync(path.join(__dirname, 'page.js'), 'utf8')})`);
const testdata = name => JSON.parse(fs.readFileSync(path.join(__dirname, '../contract/testdata', name), 'utf8'));
const plain = v => JSON.parse(JSON.stringify(v));

const PLAYER_HASH = '#/player/FAKE/a/b/series/tt0000001/tt0000001%3A1%3A1';
const MPV = {
  pause: true, 'time-pos': 61.5, duration: 1200, volume: 80, 'paused-for-cache': false, aid: 2, sid: 'no',
  'track-list': [
    {id: 1, type: 'video'}, {id: 1, type: 'audio', lang: 'ger', title: 'Stereo'}, {id: 2, type: 'audio', lang: 'jpn'},
    {id: 1, type: 'sub', lang: 'eng', title: 'SDH'}, {id: 2, type: 'sub'},
  ],
};

const hookList = values => values.reduceRight((next, memoizedState) => ({memoizedState, next}), null);
const link = (parent, ...children) => {
  children.forEach((child, i) => { child.return = parent; child.sibling = children[i + 1] ?? null; });
  parent.child = children[0] ?? null;
  return parent;
};
const fiber = (extra = {}) => ({memoizedState: null, child: null, sibling: null, return: null, alternate: null, ...extra});

// A page with a small React tree: root > shell > [sidebar, route > player].
const fakePage = ({hash = PLAYER_HASH, react = true, menu = true, mpv = null, webview = true, core = true} = {}) => {
  const calls = [], sent = [], dispatched = [], listeners = [], timers = [];
  const page = {calls, sent, dispatched, listeners, timers, visits: 0};
  const record = name => (...args) => { calls.push([name, ...args]); };
  const video = {
    state: testdata('video_state.json'),
    ...Object.fromEntries(['setPaused', 'setTime', 'setVolume', 'setMuted', 'setAudioTrack', 'setSubtitlesTrack', 'setExtraSubtitlesTrack'].map(n => [n, record(n)])),
  };
  const menuProps = {
    subtitlesTracks: video.state.subtitlesTracks,
    extraSubtitlesTracks: video.state.extraSubtitlesTracks.map(t => ({...t, subGroupOffset: 250})),
    onSubtitlesTrackSelected: record('onSubtitlesTrackSelected'),
    onExtraSubtitlesTrackSelected: record('onExtraSubtitlesTrackSelected'),
  };
  const player = {...testdata('player.json'), streamState: {subtitleSize: 100}};
  const videoRef = {current: video};
  const playerHooks = () => hookList([
    player, null, 'text', [false, []], videoRef, {current: null}, ...(menu ? [[menuProps, [1, 2]]] : []),
  ]);
  const fullscreenContext = [false, () => {}, () => {}, () => {}, true, () => {}];
  const playerFiber = fiber({
    memoizedState: playerHooks(),
    dependencies: {firstContext: {memoizedValue: 'other', next: {memoizedValue: fullscreenContext, next: null}}},
  });
  const sidebar = fiber(), route = fiber(), shell = fiber(), root = fiber();
  link(root, link(shell, sidebar, link(route, playerFiber)));
  root.stateNode = {current: root};
  // Counting reads of the sidebar shows whether the whole tree was walked.
  Object.defineProperty(sidebar, 'memoizedState', {get: () => { page.visits++; return null; }});

  const emit = message => [...listeners].forEach(l => l({data: typeof message === 'string' ? message : JSON.stringify(message)}));
  const state = {...player};
  const window = {
    location: {hash},
    chrome: webview ? {webview: {
      addEventListener: (_, l) => listeners.push(l),
      postMessage: raw => {
        const message = JSON.parse(raw);
        sent.push(message);
        const [method, name] = message.args;
        if (mpv && method === 'mpv-observe-prop' && name in mpv) emit({type: 1, args: ['mpv-prop-change', {name, data: mpv[name]}]});
      },
    }} : undefined,
    core: core ? {
      getState: async model => { page.coreReads = (page.coreReads ?? 0) + 1; assert.equal(model, 'player'); return state; },
      dispatch: async (...args) => { dispatched.push(plain(args)); },
    } : undefined,
  };
  const app = react ? {__reactContainer$abc: root} : {};
  const document = {getElementById: id => id === 'app' ? app : null, body: {children: [app]}};
  // Timers fire at once: no test waits for real time.
  const context = vm.createContext({window, document, setTimeout: (fn, ms) => { timers.push(ms); queueMicrotask(fn); }});
  const run = async (op, value = null) => plain(await script.runInContext(context)({op, value}));
  return Object.assign(page, {run, emit, window, document, video, videoRef, menuProps, player, root, shell, route, playerFiber, playerHooks, fullscreenContext, app});
};

const mpvSets = page => page.sent.filter(m => m.args[0] === 'mpv-set-prop').map(m => m.args[1]);
const observed = page => page.sent.filter(m => m.args[0] === 'mpv-observe-prop').length;

test('state converts milliseconds and reads title and episode without the core', async () => {
  const page = fakePage(), s = await page.run('state');
  assert.equal(s.status, 'ok');
  assert.equal(s.position, 2424.088);
  assert.equal(s.duration, 3022.604);
  assert.deepEqual([s.title, s.videoId, s.season, s.episode], ['Example Show - Pilot (1x1)', 'tt0000001:1:1', 1, 1]);
  assert.deepEqual([s.paused, s.buffering, s.volume, s.muted, s.fullscreen], [false, false, 100, false, false]);
  assert.deepEqual(s.audio.map(t => [t.id, t.lang, t.language, t.label, t.selected]), [
    ['EMBEDDED_1', 'ger', 'German', 'Surround', false], ['EMBEDDED_2', 'jpn', 'Japanese', '', false],
    ['EMBEDDED_3', 'en-US', 'English', 'TrueHD', true], ['EMBEDDED_4', '', '', '', false],
  ]);
  assert.deepEqual(s.embedded.map(t => t.selected), [false, false, true]);
  assert.deepEqual(s.addon.map(t => t.origin), ['Subs Addon', 'Subs Addon', 'Subs Addon']);
  assert.equal(page.coreReads, undefined);
  assert.equal(observed(page), 0);
});

test('state survives missing and null fields', async () => {
  const page = fakePage();
  page.video.state = {time: null, duration: NaN, audioTracks: null, subtitlesTracks: [null, {}, {id: 'EMBEDDED_1'}]};
  Object.assign(page.player, {title: null, seriesInfo: null, selected: null});
  const s = await page.run('state');
  assert.deepEqual([s.title, s.videoId, s.season, s.position, s.duration, s.volume], ['', '', 0, 0, 0, 0]);
  assert.deepEqual([s.audio, s.embedded.length, s.addon], [[], 1, []]);
});

test('state reports buffering while the video is not loaded', async () => {
  const page = fakePage();
  page.video.state.loaded = false;
  assert.equal((await page.run('state')).buffering, true);
});

test('addon URLs never leave the page', async () => {
  const page = fakePage();
  page.video.state.extraSubtitlesTracks = [
    {id: 'https://subs.example/SECRET/manifest.json_1', lang: 'eng', label: 'https://subs.example/SECRET/1.srt', origin: 'Subs'},
    {id: 'https://subs.example/SECRET/manifest.json_2', lang: 'local', label: 'mine.srt', origin: 'LOCAL'},
  ];
  const s = await page.run('state');
  assert.ok(!JSON.stringify(s).includes('SECRET'));
  assert.notEqual(s.addon[0].id, s.addon[1].id);
  assert.deepEqual(s.addon.map(t => [t.lang, t.label]), [['eng', ''], ['', 'mine.srt']]);
});

test('languages and labels invented by the app are dropped', async () => {
  const page = fakePage();
  page.video.state.audioTracks = [{id: 'EMBEDDED_1', lang: 'Track1', label: ''}, {id: 'EMBEDDED_2', lang: 'eng', label: 'eng'}, {id: 'EMBEDDED_3', lang: 'xx-bad-', label: 'a'}];
  const {audio} = await page.run('state');
  assert.deepEqual(audio.map(t => [t.lang, t.language, t.label]), [['', '', ''], ['eng', 'English', ''], ['xx-bad-', 'xx-bad-', 'a']]);
});

test('polling reuses the cached fiber and still sees new state', async () => {
  const page = fakePage();
  await page.run('state');
  const visits = page.visits;
  assert.ok(visits > 0);
  page.videoRef.current = {...page.video, state: {...page.video.state, time: 5000}};
  assert.equal((await page.run('state')).position, 5);
  assert.equal(page.visits, visits);
});

test('the copy of the fiber on screen is used after React swaps trees', async () => {
  const page = fakePage();
  await page.run('state');
  const visits = page.visits;
  const next = fiber({memoizedState: hookList([{...page.player, title: 'New title'}, page.videoRef, [page.menuProps, []]]), alternate: page.playerFiber});
  page.playerFiber.alternate = next;
  link(page.route, next); // the old copy still points at the route through "return"
  assert.equal((await page.run('state')).title, 'New title');
  assert.equal(page.visits, visits);
});

test('an unmounted player is dropped and a new one found', async () => {
  const page = fakePage();
  await page.run('state');
  const old = page.playerFiber;
  const fresh = {...page.video, state: {...page.video.state, time: 9000}};
  link(page.route, fiber({memoizedState: hookList([page.player, {current: fresh}, [page.menuProps, []]])}));
  old.return = null;
  assert.equal((await page.run('state')).position, 9);
});

test('outside the player nothing is active and no tree walk or mpv message happens', async () => {
  const page = fakePage({hash: '#/'});
  assert.equal((await page.run('state')).status, 'idle');
  assert.equal((await page.run('pause', true)).status, 'idle');
  assert.equal(page.visits, 0);
  assert.deepEqual(page.sent, []);
});

test('basic commands use the app setters', async () => {
  const page = fakePage();
  for (const [op, value] of [['pause', true], ['pause', false], ['seek', 12.3], ['volume', 150], ['mute', true]]) {
    assert.deepEqual(await page.run(op, value), {status: 'ok'});
  }
  assert.deepEqual(page.calls, [['setPaused', true], ['setPaused', false], ['setTime', 12300], ['setVolume', 150], ['setMuted', true]]);
  assert.deepEqual(page.sent, []);
});

test('seek stops at the end of the video', async () => {
  const page = fakePage();
  await page.run('seek', 1e300);
  assert.deepEqual(page.calls, [['setTime', 3022604]]);
});

test('fullscreen sends the window message, even with nothing playing', async () => {
  const page = fakePage({hash: '#/'});
  assert.deepEqual(await page.run('fullscreen', true), {status: 'ok'});
  assert.deepEqual(page.sent, [{id: 0, type: 6, args: ['win-set-visibility', {fullscreen: true}]}]);
});

test('fullscreen state comes from the app context, then from window events', async () => {
  const page = fakePage();
  page.fullscreenContext[0] = true;
  assert.equal((await page.run('state')).fullscreen, true);
  page.playerFiber.dependencies = null;
  assert.equal((await page.run('state')).fullscreen, false);
  page.emit('not json win-visibility-changed');
  page.emit({type: 1, args: ['win-visibility-changed', {isFullscreen: true}]});
  assert.equal((await page.run('state')).fullscreen, true);
});

test('the listener is added once, and again after a reload', async () => {
  const page = fakePage();
  await page.run('state'); await page.run('state'); await page.run('pause', true);
  assert.equal(page.listeners.length, 1);
  delete page.window.__stremioRemotePlayback; // a reload starts with a clean window
  page.listeners.length = 0;
  await page.run('state');
  assert.equal(page.listeners.length, 1);
});

test('audio is switched and remembered with the current stream state', async () => {
  const page = fakePage();
  assert.deepEqual(await page.run('audio', 'EMBEDDED_2'), {status: 'ok'});
  assert.deepEqual(page.calls, [['setAudioTrack', 'EMBEDDED_2']]);
  assert.deepEqual(page.dispatched, [[{action: 'Player', args: {action: 'StreamStateChanged', args: {
    state: {subtitleSize: 100, audioTrack: {id: 'EMBEDDED_2', language: 'jpn'}},
  }}}, 'player']]);
  await page.run('audio', 'EMBEDDED_4');
  assert.deepEqual(page.dispatched[1][0].args.args.state.audioTrack, {id: 'EMBEDDED_4'});
});

test('audio still switches when the choice cannot be saved', async () => {
  const page = fakePage({core: false});
  assert.deepEqual(await page.run('audio', 'EMBEDDED_1'), {status: 'ok'});
  assert.deepEqual(page.calls, [['setAudioTrack', 'EMBEDDED_1']]);
});

test('subtitles pass the track object to the app, and null for off', async () => {
  const page = fakePage(), {addon} = await page.run('state');
  assert.deepEqual(await page.run('subtitle', 'EMBEDDED_2'), {status: 'ok'});
  assert.deepEqual(await page.run('subtitle', addon[2].id), {status: 'ok'});
  assert.deepEqual(await page.run('subtitle', ''), {status: 'ok'});
  assert.equal(page.calls[0][1], page.menuProps.subtitlesTracks[1]);
  assert.equal(page.calls[1][1], page.menuProps.extraSubtitlesTracks[2]);
  assert.deepEqual(page.calls.map(c => c[0]), ['onSubtitlesTrackSelected', 'onExtraSubtitlesTrackSelected', 'onSubtitlesTrackSelected']);
  assert.equal(page.calls[2][1], null);
  assert.deepEqual(page.dispatched, []); // the app saves these itself
});

test('unknown tracks and operations are invalid', async () => {
  const page = fakePage();
  for (const [op, id] of [['audio', 'EMBEDDED_9'], ['subtitle', 'EMBEDDED_9'], ['subtitle', 'addon_nope'], ['subtitle', 'https://subs.example_1'], ['subtitle', '"});alert(1)//'], ['nope', 1]]) {
    assert.deepEqual(await page.run(op, id), {status: 'invalid'}, `${op} ${id}`);
  }
  assert.deepEqual([page.calls, page.sent], [[], []]);
});

test('without the app track handler, embedded still works and addon is unsupported', async () => {
  const page = fakePage({menu: false}), {addon} = await page.run('state');
  assert.deepEqual(await page.run('subtitle', addon[0].id), {status: 'unsupported'});
  assert.deepEqual(await page.run('subtitle', 'EMBEDDED_2'), {status: 'ok'});
  assert.deepEqual(await page.run('subtitle', ''), {status: 'ok'});
  assert.deepEqual(page.calls, [['setSubtitlesTrack', 'EMBEDDED_2'], ['setSubtitlesTrack', null]]);
  const states = page.dispatched.map(d => d[0].args.args.state);
  assert.deepEqual(states[0].subtitleTrack, {id: 'EMBEDDED_2', language: 'ja', embedded: true});
  assert.deepEqual(states.map(s => s.subtitlesEnabled), [true, false]);
});

test('fallback reads state through mpv', async () => {
  for (const react of [false, true]) {
    const page = fakePage({react, mpv: MPV});
    if (react) link(page.route); // React works, but the player hooks are gone
    const s = await page.run('state');
    assert.deepEqual([s.status, s.title, s.paused, s.position, s.duration, s.volume, s.muted], ['ok', 'Example Show - Pilot (1x1)', true, 61.5, 1200, 80, false]);
    assert.deepEqual(s.audio.map(t => [t.id, t.lang, t.label, t.selected]), [['EMBEDDED_1', 'ger', 'Stereo', false], ['EMBEDDED_2', 'jpn', '', true]]);
    assert.deepEqual(s.embedded.map(t => [t.id, t.lang, t.label, t.selected]), [['EMBEDDED_1', 'eng', 'SDH', false], ['EMBEDDED_2', '', '', false]]);
    const count = observed(page);
    page.emit({type: 1, args: ['mpv-prop-change', {name: 'time-pos', data: 70}]});
    assert.equal((await page.run('state')).position, 70);
    assert.equal(observed(page), count); // asked only once
    page.emit({type: 1, args: ['mpv-event-ended', {reason: 'stop'}]});
    assert.equal((await page.run('state')).status, 'idle');
  }
});

test('fallback commands send the exact mpv messages', async () => {
  const page = fakePage({react: false, mpv: MPV});
  for (const [op, value] of [['pause', false], ['seek', 90.5], ['seek', 5000], ['volume', 200], ['mute', true], ['audio', 'EMBEDDED_1'], ['subtitle', 'EMBEDDED_1'], ['subtitle', '']]) {
    assert.deepEqual(await page.run(op, value), {status: 'ok'}, op);
  }
  assert.deepEqual(mpvSets(page), [['pause', false], ['time-pos', 90.5], ['time-pos', 1200], ['volume', 200], ['mute', 'yes'], ['aid', '1'], ['sid', '1'], ['sid', 'no']]);
  assert.ok(page.sent.every(m => m.id === 0 && m.type === 6));
  assert.equal((await page.run('state')).muted, true);
  await page.run('mute', false);
  assert.deepEqual(mpvSets(page).at(-1), ['mute', 'no']);
  assert.deepEqual(await page.run('subtitle', 'addon_abc'), {status: 'unsupported'});
  assert.deepEqual(await page.run('audio', 'EMBEDDED_7'), {status: 'invalid'});
});

test('one missing setter falls back to mpv for that command only', async () => {
  const page = fakePage();
  delete page.video.setPaused;
  await page.run('pause', true); await page.run('mute', true);
  assert.deepEqual(mpvSets(page), [['pause', true]]);
  assert.deepEqual(page.calls, [['setMuted', true]]);
});

test('fallback with a silent mpv gives up after the timeout', async () => {
  const page = fakePage({react: false});
  assert.equal((await page.run('state')).status, 'idle');
  assert.deepEqual(page.timers, [1000]);
});

test('no app hooks and no shell is unsupported', async () => {
  const page = fakePage({react: false, webview: false});
  for (const op of ['state', 'pause', 'fullscreen']) assert.equal((await page.run(op, true)).status, 'unsupported');
});
