// Runs inside the Stremio page. Must stay one function expression: the Evaluator calls it with request.
// Never return URLs, deep links or caught error text: they can hold private debrid keys.
// Posters are the exception: publicPoster in Go drops the unsafe ones before anything leaves the program.
async (request) => {
  const core = window.core;
  if (!core) return { error: 'unavailable' };

  const playerLink = (item) => {
    const link = item?.deepLinks?.player;
    return typeof link === 'string' && link.startsWith('#/player/') ? link : null;
  };

  // cyrb53: compact and synchronous. It only identifies a stream, it does not protect anything.
  const hash = (text) => {
    let a = 0xdeadbeef, b = 0x41c6ce57;
    for (let i = 0; i < text.length; i++) {
      const code = text.charCodeAt(i);
      a = Math.imul(a ^ code, 2654435761);
      b = Math.imul(b ^ code, 1597334677);
    }
    a = Math.imul(a ^ (a >>> 16), 2246822507) ^ Math.imul(b ^ (b >>> 13), 3266489909);
    b = Math.imul(b ^ (b >>> 16), 2246822507) ^ Math.imul(a ^ (a >>> 13), 3266489909);
    return (4294967296 * (2097151 & b) + (a >>> 0)).toString(36);
  };

  // Only the encoded stream part of the link is hashed: the meta part can change while metadata loads.
  const streamKey = (videoId, addon, stream) =>
    hash(JSON.stringify([videoId, addon.transportUrl, playerLink(stream).split('/')[2]]));

  // A movie can carry one video without season and episode. That is not an episode.
  const numbered = (videos) =>
    (videos ?? []).filter((v) => Number.isInteger(v.season) && Number.isInteger(v.episode));

  const readPlayer = async () => {
    const player = await core.getState('player');
    const selected = player?.selected;
    if (!selected?.metaRequest) return null;
    const meta = player.metaItem?.type === 'Ready' ? player.metaItem.content : null;
    return {
      title: meta?.name || player.title || '',
      metaLoading: player.metaItem?.type === 'Loading',
      metaPath: selected.metaRequest.path,
      streamType: selected.streamRequest?.path.type ?? selected.metaRequest.path.type,
      videoId: selected.streamRequest?.path.id ?? '',
      addonUrl: selected.streamRequest?.base ?? null,
      bingeGroup: selected.stream?.behaviorHints?.bingeGroup || null,
      nextVideo: player.nextVideo ?? null,
      episodes: numbered(meta?.videos),
    };
  };

  const neighbour = (player, delta) => {
    const current = player.episodes.find((v) => v.id === player.videoId);
    if (!current) return null;
    const run = player.episodes.filter((v) => (v.season === 0) === (current.season === 0));
    const video = run[run.indexOf(current) + delta];
    return video && !video.upcoming ? video : null;
  };

  const checkVideo = (player, videoId) => {
    // Episodes of a title that is not playing are not known here; the app only finds no streams for a wrong one.
    if (videoId === player.videoId || !player.episodes) return null;
    const video = player.episodes.find((v) => v.id === videoId);
    if (!video) return 'notFound';
    return video.upcoming ? 'invalid' : null;
  };

  const continues = (player, addon, stream) =>
    player.bingeGroup !== null && addon.transportUrl === player.addonUrl &&
    stream.behaviorHints?.bingeGroup === player.bingeGroup;

  const search = async (query) => {
    const read = () => core.getState('search');
    const isLoaded = (state) => state?.selected?.extra?.some(([name, value]) => name === 'search' && value === query);
    let state = await read();
    if (!isLoaded(state)) {
      await core.dispatch({
        action: 'Load',
        args: { model: 'CatalogsWithExtra', args: { type: null, extra: [['search', query]] } },
      }, 'search');
      state = await read();
      if (!isLoaded(state)) return { error: 'unsupported' };
    }
    // The app asks each addon only when its row is needed.
    if (state.catalogs.some((catalog) => !catalog.content)) {
      const range = { start: 0, end: state.catalogs.length - 1 };
      await core.dispatch({ action: 'CatalogsWithExtra', args: { action: 'LoadRange', args: range } }, 'search');
      state = await read();
    }
    const groups = state.catalogs.map((catalog) => ({
      name: catalog.name || '',
      type: catalog.type || '',
      addon: catalog.addon?.manifest?.name || '',
      status: addonStatus(catalog),
      items: (catalog.content?.type === 'Ready' ? catalog.content.content : []).map((item) => ({
        type: item.type,
        id: item.id,
        name: item.name || '',
        year: item.releaseInfo || '',
        poster: item.poster || '',
      })),
    }));
    return { results: { loading: groups.some((group) => group.status === 'loading'), groups } };
  };

  const listEpisodeInfo = (episodes, currentId) => episodes.map((v) => ({
    id: v.id,
    title: v.title || '',
    season: v.season,
    episode: v.episode,
    released: v.released || '',
    watched: v.watched === true,
    upcoming: v.upcoming === true,
    current: v.id === currentId,
  }));

  const readTitle = async ({ type, id }) => {
    const details = await core.getState('meta_details');
    const path = details?.selected?.metaPath;
    return path?.id === id && path.type === type ? details : null;
  };

  const trailerLink = (meta) => (meta.trailerStreams ?? []).map(playerLink).find(Boolean) ?? null;

  // ponytail: titles whose videos have no season and episode, such as channels, show nothing to play.
  const openTitle = async (player, title) => {
    let details = await readTitle(title);
    if (!details) {
      await loadDetails(title, null);
      details = await readTitle(title);
      if (!details) return { error: 'unsupported' };
    }
    const content = details.metaItem?.content;
    if (!content || content.type === 'Loading') return { title: { loading: true, episodes: [] } };
    if (content.type !== 'Ready') return { error: 'notFound' };
    const meta = content.content;
    const episodes = numbered(meta.videos);
    return {
      title: {
        loading: false,
        name: meta.name || '',
        description: meta.description || '',
        year: meta.releaseInfo || '',
        poster: meta.poster || '',
        videoId: episodes.length ? '' : meta.behaviorHints?.defaultVideoId || (meta.videos?.length ? '' : meta.id),
        hasTrailer: trailerLink(meta) !== null,
        episodes: listEpisodeInfo(episodes, player?.videoId),
      },
    };
  };

  const playTrailer = async (title) => {
    const content = (await readTitle(title))?.metaItem?.content;
    const link = content?.type === 'Ready' ? trailerLink(content.content) : null;
    if (!link) return { error: 'notFound' };
    location.hash = link;
    return { status: 'started' };
  };

  // The streams functions below take what is playing, or for another title a stand-in without a playing stream.
  const contextFor = (player, title) => {
    if (!title || (player?.metaPath.id === title.id && player.metaPath.type === title.type)) return player;
    return { metaPath: title, streamType: title.type, videoId: '', addonUrl: null, bingeGroup: null, episodes: null };
  };

  // Returns null when the app currently holds the streams of another video.
  const readStreams = async (player, videoId) => {
    const details = await core.getState('meta_details');
    const selected = details?.selected;
    return selected?.streamPath?.id === videoId && selected.metaPath?.id === player.metaPath.id ? details.streams : null;
  };

  const loadDetails = (title, streamPath) => core.dispatch({
    action: 'Load',
    args: {
      model: 'MetaDetails',
      args: { metaPath: { resource: 'meta', type: title.type, id: title.id, extra: [] }, streamPath, guessStream: false },
    },
  }, 'meta_details');

  // ponytail: the app holds one stream list, so two phones listing different episodes reload it in turn.
  // Caching lists per video in Go would fix that.
  const loadStreams = async (player, videoId) => {
    const loaded = await readStreams(player, videoId);
    if (loaded) return loaded;
    await loadDetails(player.metaPath, { resource: 'stream', type: player.streamType, id: videoId, extra: [] });
    return readStreams(player, videoId);
  };

  // Streams without a player link (external pages) are left out: the remote cannot play them.
  const playable = (entry) => entry.content?.type === 'Ready' ? entry.content.content.filter(playerLink) : [];

  const isEmptyContent = (content) => content?.type === 'Err' && content.content?.type === 'EmptyContent';

  // Works for catalogs too: one that was not requested yet has no content at all.
  const addonStatus = ({ content }) => {
    if (!content || content.type === 'Loading') return 'loading';
    return content.type === 'Ready' || isEmptyContent(content) ? 'ready' : 'error';
  };

  const listEpisodes = (player) => {
    if (player.metaLoading) return { error: 'unavailable' };
    return {
      series: {
        title: player.title,
        hasPrev: neighbour(player, -1) !== null,
        hasNext: neighbour(player, 1) !== null,
        episodes: listEpisodeInfo(player.episodes, player.videoId),
      },
    };
  };

  const listStreams = async (player, videoId) => {
    const error = checkVideo(player, videoId);
    if (error) return { error };
    const entries = await loadStreams(player, videoId);
    if (!entries) return { error: 'unsupported' };
    const addons = entries.map((entry) => ({
      addon: entry.addon.manifest?.name || '',
      status: addonStatus(entry),
      streams: playable(entry).map((stream) => ({
        key: streamKey(videoId, entry.addon, stream),
        name: stream.name || '',
        description: stream.description || '',
        lastUsed: stream.lastUsed === true,
        continues: continues(player, entry.addon, stream),
      })),
    }));
    return { list: { videoId, loading: addons.some((a) => a.status === 'loading'), addons } };
  };

  const playStream = async (player, videoId, key) => {
    const error = checkVideo(player, videoId);
    if (error) return { error };
    for (const entry of await readStreams(player, videoId) ?? []) {
      const stream = playable(entry).find((s) => streamKey(videoId, entry.addon, s) === key);
      if (stream) {
        location.hash = playerLink(stream);
        return { status: 'started', videoId };
      }
    }
    return { error: 'notFound' };
  };

  // Answers "loading" while the addon of the playing stream has not replied; the caller asks again
  // with load: false, so a list opened by someone else in the meantime is not replaced.
  const playEpisode = async (player, { videoId: wanted, delta, load }) => {
    const videoId = delta ? neighbour(player, delta)?.id : wanted;
    if (!videoId) return { error: 'notFound' };
    const error = checkVideo(player, videoId);
    if (error) return { error };
    if (videoId === player.videoId) return { status: 'started', videoId };

    const nextLink = player.nextVideo?.id === videoId ? playerLink(player.nextVideo) : null;
    if (nextLink) {
      await core.dispatch({ action: 'Player', args: { action: 'NextVideo' } }, 'player');
      location.hash = nextLink;
      return { status: 'started', videoId };
    }

    if (player.bingeGroup === null || player.addonUrl === null) return { status: 'needsStream', videoId };
    const entries = await (load ? loadStreams : readStreams)(player, videoId);
    const sameAddon = (entries ?? []).filter((e) => e.addon.transportUrl === player.addonUrl);
    for (const entry of sameAddon) {
      const match = playable(entry).find((s) => continues(player, entry.addon, s));
      if (match) {
        location.hash = playerLink(match);
        return { status: 'started', videoId };
      }
    }
    const isWaiting = sameAddon.some((e) => addonStatus(e) === 'loading');
    return { status: isWaiting ? 'loading' : 'needsStream', videoId };
  };

  try {
    if (request.op === 'search') return await search(request.query);
    if (request.op === 'playTrailer') return await playTrailer(request.title);
    const playing = await readPlayer();
    if (request.op === 'title') return await openTitle(playing, request.title);
    const player = contextFor(playing, request.title);
    if (!player) return { error: 'notFound' };
    switch (request.op) {
      case 'episodes': return listEpisodes(player);
      case 'streams': return await listStreams(player, request.videoId);
      case 'playStream': return await playStream(player, request.videoId, request.key);
      case 'playEpisode': return await playEpisode(player, request);
    }
  } catch {
    // Falls through: an unexpected state shape means the app changed.
  }
  return { error: 'unsupported' };
}
