'use strict';
// Runs the embedded page script against a fake window.core. Run: node --test internal/library/page.test.js
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, 'page.js'), 'utf8');
const sample = (name) => JSON.parse(fs.readFileSync(path.join(__dirname, '../contract/testdata', name), 'utf8'));

const E1 = 'tt0000001:1:1', E2 = 'tt0000001:1:2', S2E1 = 'tt0000001:2:1', SPECIAL = 'tt0000001:0:1';
const HOME = '#/player/PLAYING';
const episode = (season, number, extra = {}) =>
  ({ id: `tt0000001:${season}:${number}`, title: `S${season}E${number}`, season, episode: number, upcoming: false, watched: false, ...extra });

const setup = (change = () => {}) => {
  const player = sample('player.json');
  const loaded = sample('meta_details.json');
  const page = { player, loaded, search: { selected: null, catalogs: [] }, catalogs: [], details: { selected: null, streams: [] }, dispatched: [], location: { hash: HOME } };
  page.setCurrent = (id) => { player.selected.streamRequest.path.id = id; };
  page.setVideos = (...videos) => { player.metaItem.content.videos = videos; };
  change(page);
  const core = {
    getState: async (model) => structuredClone({ player: page.player, meta_details: page.details, search: page.search }[model]),
    dispatch: async (action, model) => {
      page.dispatched.push({ action: structuredClone(action), model });
      if (model === 'meta_details') page.details = { ...page.loaded, selected: action.args.args };
      if (model === 'search' && action.action === 'Load') {
        page.search = { selected: action.args.args, catalogs: page.catalogs.map((c) => ({ ...c, content: null })) };
      } else if (model === 'search') page.search.catalogs = page.catalogs;
    },
  };
  const context = vm.createContext({ window: { core }, location: page.location });
  // The evaluator sends arguments and results as JSON, so do the same here.
  page.call = async (request) => {
    context.input = JSON.stringify(request);
    return JSON.parse(await vm.runInContext(`(${source})(JSON.parse(input)).then(JSON.stringify)`, context));
  };
  page.loads = () => page.dispatched.filter((d) => d.action.action === 'Load').length;
  page.step = (delta) => page.call({ op: 'playEpisode', delta, load: true });
  page.play = (videoId, load = true) => page.call({ op: 'playEpisode', videoId, load });
  page.steps = async () => {
    const { series } = await page.call({ op: 'episodes' });
    return [series.hasPrev, series.hasNext];
  };
  return page;
};
const withoutNextLink = (page) => { page.player.nextVideo.deepLinks.player = null; };

test('episodes: lists the sample series and marks the current one', async () => {
  const { series } = await setup().call({ op: 'episodes' });
  assert.equal(series.title, 'Example Show');
  assert.deepEqual(series.episodes[1], {
    id: E1, title: 'Pilot', season: 1, episode: 1, released: '2021-01-01T00:00:00.000Z', watched: true, upcoming: false, current: true,
  });
  assert.equal(series.episodes.filter((e) => e.current).length, 1);
});

test('first episode has no previous, and a special is not used as one', async () => {
  const page = setup();
  assert.deepEqual(await page.steps(), [false, true]);
  assert.deepEqual(await page.step(-1), { error: 'notFound' });
});

test('last episode has no next', async () => {
  const page = setup((p) => { p.setVideos(episode(1, 1), episode(1, 2), episode(0, 1)); p.setCurrent(E2); });
  assert.deepEqual(await page.steps(), [true, false]);
  assert.deepEqual(await page.step(1), { error: 'notFound' });
});

test('upcoming next episode is not playable', async () => {
  const page = setup((p) => p.setCurrent(E2));
  assert.deepEqual(await page.steps(), [true, false]);
  assert.deepEqual(await page.play(S2E1), { error: 'invalid' });
  assert.deepEqual(await page.call({ op: 'streams', videoId: S2E1 }), { error: 'invalid' });
  assert.equal(page.dispatched.length, 0);
});

test('steps cross a season boundary and numbering gaps', async () => {
  const videos = [episode(1, 1), episode(1, 4), episode(2, 1), episode(0, 1)];
  const page = setup((p) => { p.setVideos(...videos); p.setCurrent('tt0000001:1:4'); });
  assert.equal((await page.step(1)).videoId, S2E1);
  assert.equal((await page.step(-1)).videoId, E1);
});

test('specials step only through specials', async () => {
  const page = setup((p) => { p.setVideos(episode(0, 1), episode(0, 2), episode(1, 1)); p.setCurrent('tt0000001:0:2'); });
  assert.deepEqual(await page.steps(), [true, false]);
  assert.equal((await page.step(-1)).videoId, SPECIAL);
});

test('movie has no episodes but its streams can be listed', async () => {
  const page = setup((p) => { p.setVideos({ id: 'tt9', title: 'Film' }); p.setCurrent('tt9'); p.player.nextVideo = null; });
  assert.deepEqual((await page.call({ op: 'episodes' })).series, { title: 'Example Show', hasPrev: false, hasNext: false, episodes: [] });
  assert.equal((await page.call({ op: 'streams', videoId: 'tt9' })).list.videoId, 'tt9');
});

test('episodes: metadata still loading is an error, not an empty list', async () => {
  const page = setup((p) => { p.player.metaItem = { type: 'Loading' }; });
  assert.deepEqual(await page.call({ op: 'episodes' }), { error: 'unavailable' });
});

test('streams: sends the load the app expects', async () => {
  const page = setup();
  await page.call({ op: 'streams', videoId: E2 });
  assert.deepEqual(page.dispatched, [{
    model: 'meta_details',
    action: { action: 'Load', args: { model: 'MetaDetails', args: {
      metaPath: { resource: 'meta', type: 'series', id: 'tt0000001', extra: [] },
      streamPath: { resource: 'stream', type: 'series', id: E2, extra: [] },
      guessStream: false,
    } } },
  }]);
});

test('streams: polling reads progress without loading again and keys stay stable', async () => {
  const page = setup();
  const first = (await page.call({ op: 'streams', videoId: E2 })).list;
  assert.equal(first.loading, true);
  page.details.streams[2].content = { type: 'Ready', content: [] };
  // The meta part of the link may change while metadata loads.
  page.details.streams[0].content.content[0].deepLinks.player += '/addon/meta/series';
  const second = (await page.call({ op: 'streams', videoId: E2 })).list;
  assert.equal(second.loading, false);
  assert.equal(page.loads(), 1);
  assert.deepEqual(second.addons[0], first.addons[0]);
  assert.equal(new Set(first.addons[0].streams.map((s) => s.key)).size, 2);
});

test('streams: one addon failing does not hide the others; empty is ready', async () => {
  const page = setup((p) => p.loaded.streams.push({
    addon: { transportUrl: 'https://addon-d.example', manifest: { name: 'Addon D' } },
    content: { type: 'Err', content: { type: 'Env', content: { code: 1, message: 'https://secret.example/key' } } },
  }));
  const { list } = await page.call({ op: 'streams', videoId: E2 });
  assert.deepEqual(list.addons.map((a) => [a.addon, a.status, a.streams.length]),
    [['Addon A', 'ready', 2], ['Addon B', 'ready', 0], ['Addon C', 'loading', 0], ['Addon D', 'error', 0]]);
});

test('streams: text is verbatim, continuity is marked, nothing private is returned', async () => {
  const text = '  <b>4K</b>\r\n👤 9\t💾 6.4 GB\n';
  const page = setup((p) => Object.assign(p.loaded.streams[0].content.content[1], { name: text, description: text, url: 'https://debrid.example/SECRET' }));
  const reply = await page.call({ op: 'streams', videoId: E2 });
  const [other, match] = reply.list.addons[0].streams;
  assert.deepEqual([match.name, match.description], [text, text]);
  assert.deepEqual([other.continues, match.continues], [false, true]);
  assert.deepEqual(Object.keys(match).sort(), ['continues', 'description', 'key', 'lastUsed', 'name']);
  assert.doesNotMatch(JSON.stringify(reply), /https?:|#\/player|SECRET|FAKE/);
});

test('streams: entries without a player link are left out', async () => {
  const page = setup((p) => { p.loaded.streams[0].content.content[0].deepLinks.player = 'https://evil.example'; });
  assert.equal((await page.call({ op: 'streams', videoId: E2 })).list.addons[0].streams.length, 1);
});

test('playStream: plays the listed stream', async () => {
  const page = setup();
  const { list } = await page.call({ op: 'streams', videoId: E2 });
  const reply = await page.call({ op: 'playStream', videoId: E2, key: list.addons[0].streams[1].key });
  assert.deepEqual(reply, { status: 'started', videoId: E2 });
  assert.equal(page.location.hash, '#/player/FAKE-A2');
});

test('playStream: stale, foreign and link-like keys never navigate', async () => {
  const page = setup();
  const { key } = (await page.call({ op: 'streams', videoId: E2 })).list.addons[0].streams[0];
  for (const bad of ['', 'nope', '#/player/FAKE-A1', 'https://evil.example']) {
    assert.deepEqual(await page.call({ op: 'playStream', videoId: E2, key: bad }), { error: 'notFound' });
  }
  await page.call({ op: 'streams', videoId: SPECIAL });
  assert.deepEqual(await page.call({ op: 'playStream', videoId: E2, key }), { error: 'notFound' });
  assert.deepEqual(await page.call({ op: 'playStream', videoId: SPECIAL, key }), { error: 'notFound' });
  assert.equal(page.location.hash, HOME);
});

test('next: uses the NextVideo action and the link chosen by the app', async () => {
  for (const go of [(p) => p.step(1), (p) => p.play(E2)]) {
    const page = setup();
    assert.deepEqual(await go(page), { status: 'started', videoId: E2 });
    assert.deepEqual(page.dispatched, [{ model: 'player', action: { action: 'Player', args: { action: 'NextVideo' } } }]);
    assert.equal(page.location.hash, '#/player/FAKE-NEXT');
  }
});

test('next: without a safe app link, falls back to addon and bingeGroup', async () => {
  for (const link of [null, 'https://evil.example', '#/detail/series/x']) {
    const page = setup((p) => { p.player.nextVideo.deepLinks.player = link; });
    assert.deepEqual(await page.step(1), { status: 'started', videoId: E2 });
    assert.equal(page.location.hash, '#/player/FAKE-A2');
  }
});

test('continuity: no match, no bingeGroup or another addon needs a stream', async () => {
  const cases = {
    'different group': (p) => { p.player.selected.stream.behaviorHints.bingeGroup = 'other'; },
    'no group': (p) => {
      delete p.player.selected.stream.behaviorHints.bingeGroup;
      delete p.loaded.streams[0].content.content[0].behaviorHints.bingeGroup;
    },
    'empty group': (p) => {
      p.player.selected.stream.behaviorHints.bingeGroup = '';
      p.loaded.streams[0].content.content[0].behaviorHints.bingeGroup = '';
    },
    'same group, other addon': (p) => { p.player.selected.streamRequest.base = 'https://addon-b.example/manifest.json'; },
    'addon failed': (p) => { p.loaded.streams[0].content = { type: 'Err', content: 'Timeout' }; },
  };
  for (const [name, change] of Object.entries(cases)) {
    const page = setup((p) => { withoutNextLink(p); change(p); });
    assert.deepEqual(await page.play(E2), { status: 'needsStream', videoId: E2 }, name);
    assert.equal(page.location.hash, HOME, name);
  }
});

test('continuity: waits only for the addon of the playing stream', async () => {
  const page = setup((p) => { withoutNextLink(p); p.answer = p.loaded.streams[0].content; p.loaded.streams[0].content = { type: 'Loading' }; });
  assert.deepEqual(await page.play(E2), { status: 'loading', videoId: E2 });
  page.details.streams[0].content = page.answer; // Addon C is still loading
  assert.deepEqual(await page.play(E2, false), { status: 'started', videoId: E2 });
  assert.equal(page.loads(), 1);
});

test('continuity: waiting gives up when another list was opened', async () => {
  const page = setup((p) => { withoutNextLink(p); p.loaded.streams[0].content = { type: 'Loading' }; });
  await page.play(E2);
  await page.call({ op: 'streams', videoId: SPECIAL });
  assert.deepEqual(await page.play(E2, false), { status: 'needsStream', videoId: E2 });
  assert.equal(page.loads(), 2);
});

test('playing the current episode again does not restart it', async () => {
  const page = setup();
  assert.deepEqual(await page.play(E1), { status: 'started', videoId: E1 });
  assert.equal(page.location.hash, HOME);
});

test('unknown video, nothing playing, app not ready and changed app', async () => {
  const page = setup();
  assert.deepEqual(await page.play('tt9:1:1'), { error: 'notFound' });
  assert.deepEqual(await page.call({ op: 'streams', videoId: 'tt9:1:1' }), { error: 'notFound' });
  assert.equal(page.dispatched.length, 0);
  page.player = { selected: null };
  assert.deepEqual(await page.call({ op: 'episodes' }), { error: 'notFound' });
  page.player = { selected: { metaRequest: {} } };
  assert.deepEqual(await page.call({ op: 'episodes' }), { error: 'unsupported' });
  const booting = vm.runInNewContext(`(${source})({op: 'episodes'})`, { window: {} });
  assert.equal((await booting).error, 'unavailable');
});

const catalog = (name, content) => ({ name, type: 'movie', addon: { transportUrl: 'https://addon.example/SECRET', manifest: { name: 'Addon A' } }, content });

test('search: asks every catalog once and reports each one', async () => {
  const item = { id: 'tt5', type: 'movie', name: 'Film', releaseInfo: '2020', poster: null, deepLinks: { player: 'https://x.example/SECRET' } };
  const page = setup((p) => {
    p.catalogs = [
      catalog('Popular', { type: 'Ready', content: [item] }),
      catalog('New', { type: 'Loading' }),
      catalog('Broken', { type: 'Err', content: { type: 'Env', content: 'SECRET' } }),
      catalog('Empty', { type: 'Err', content: { type: 'EmptyContent' } }),
    ];
  });
  const first = await page.call({ op: 'search', query: 'film' });
  assert.deepEqual(first.results.groups.map((g) => [g.name, g.status]), [['Popular', 'ready'], ['New', 'loading'], ['Broken', 'error'], ['Empty', 'ready']]);
  assert.deepEqual(first.results.groups[0].items, [{ type: 'movie', id: 'tt5', name: 'Film', year: '2020', poster: '' }]);
  assert.equal(first.results.loading, true);
  assert.doesNotMatch(JSON.stringify(first), /SECRET/);
  await page.call({ op: 'search', query: 'film' });
  assert.deepEqual(page.dispatched.map((d) => d.action), [
    { action: 'Load', args: { model: 'CatalogsWithExtra', args: { type: null, extra: [['search', 'film']] } } },
    { action: 'CatalogsWithExtra', args: { action: 'LoadRange', args: { start: 0, end: 3 } } },
  ]);
  await page.call({ op: 'search', query: 'other' });
  assert.equal(page.dispatched.length, 4);
});

const MOVIE = { type: 'movie', id: 'tt9' };
const openTitle = async (content) => {
  const page = setup((p) => { p.player = { selected: null }; p.loaded.metaItem = { content }; });
  return [await page.call({ op: 'title', title: MOVIE }), page];
};

test('title: movie, series, video without numbers, loading and failed', async () => {
  const ready = (meta) => ({ type: 'Ready', content: { id: 'tt9', name: 'Film', videos: [], ...meta } });
  const [movie] = await openTitle(ready({ behaviorHints: { defaultVideoId: 'tt9' } }));
  assert.deepEqual([movie.title.name, movie.title.videoId, movie.title.episodes], ['Film', 'tt9', []]);
  const [series] = await openTitle(ready({ videos: [episode(1, 1), episode(1, 2)] }));
  assert.deepEqual([series.title.videoId, series.title.episodes.length], ['', 2]);
  const [channel] = await openTitle(ready({ videos: [{ id: 'a' }, { id: 'b' }] }));
  assert.deepEqual([channel.title.videoId, channel.title.episodes], ['', []]);
  assert.equal((await openTitle({ type: 'Loading' }))[0].title.loading, true);
  assert.deepEqual((await openTitle({ type: 'Err', content: 'x' }))[0], { error: 'notFound' });
});

test('title: streams of a title that is not playing can be listed and played', async () => {
  const page = setup((p) => { p.player = { selected: null }; });
  const { list } = await page.call({ op: 'streams', title: MOVIE, videoId: 'tt9' });
  assert.equal(list.addons[0].streams.some((s) => s.continues), false);
  assert.deepEqual(page.dispatched[0].action.args.args.metaPath, { resource: 'meta', ...MOVIE, extra: [] });
  const key = list.addons[0].streams[0].key;
  assert.deepEqual(await page.call({ op: 'playStream', title: { type: 'movie', id: 'other' }, videoId: 'tt9', key }), { error: 'notFound' });
  assert.deepEqual(await page.call({ op: 'playStream', title: MOVIE, videoId: 'tt9', key }), { status: 'started', videoId: 'tt9' });
  assert.equal(page.location.hash, '#/player/FAKE-A1');
});

test('title: the playing title keeps its continuity marks', async () => {
  const page = setup();
  const { list } = await page.call({ op: 'streams', title: { type: 'series', id: 'tt0000001' }, videoId: E2 });
  assert.equal(list.addons[0].streams[1].continues, true);
});

test('trailer: plays the first one with a player link, only for the open title', async () => {
  const trailers = [{ deepLinks: { player: null } }, { deepLinks: { player: '#/player/FAKE-TRAILER' } }];
  const withTrailers = (trailerStreams) => openTitle({ type: 'Ready', content: { id: 'tt9', name: 'Film', videos: [], trailerStreams } });
  const [reply, page] = await withTrailers(trailers);
  assert.equal(reply.title.hasTrailer, true);
  assert.doesNotMatch(JSON.stringify(reply), /FAKE/);
  assert.deepEqual(await page.call({ op: 'playTrailer', title: { type: 'movie', id: 'other' } }), { error: 'notFound' });
  assert.equal(page.location.hash, HOME);
  assert.deepEqual(await page.call({ op: 'playTrailer', title: MOVIE }), { status: 'started' });
  assert.equal(page.location.hash, '#/player/FAKE-TRAILER');

  for (const none of [undefined, [], [{ deepLinks: { player: 'https://evil.example' } }]]) {
    const [empty, other] = await withTrailers(none);
    assert.equal(empty.title.hasTrailer, false);
    assert.deepEqual(await other.call({ op: 'playTrailer', title: MOVIE }), { error: 'notFound' });
  }
});
