// Runs inside the Stremio page. Must stay one function expression: the Evaluator calls it with request.
// Never return URLs, deep links or caught error text: they can hold private debrid keys.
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
      // A movie can carry one video without season and episode. That is not an episode.
      episodes: (meta?.videos ?? []).filter((v) => Number.isInteger(v.season) && Number.isInteger(v.episode)),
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
    if (videoId === player.videoId) return null;
    const video = player.episodes.find((v) => v.id === videoId);
    if (!video) return 'notFound';
    return video.upcoming ? 'invalid' : null;
  };

  const continues = (player, addon, stream) =>
    player.bingeGroup !== null && addon.transportUrl === player.addonUrl &&
    stream.behaviorHints?.bingeGroup === player.bingeGroup;

  // Returns null when the app currently holds the streams of another video.
  const readStreams = async (player, videoId) => {
    const details = await core.getState('meta_details');
    const selected = details?.selected;
    return selected?.streamPath?.id === videoId && selected.metaPath?.id === player.metaPath.id ? details.streams : null;
  };

  // ponytail: the app holds one stream list, so two phones listing different episodes reload it in turn.
  // Caching lists per video in Go would fix that.
  const loadStreams = async (player, videoId) => {
    const loaded = await readStreams(player, videoId);
    if (loaded) return loaded;
    const metaPath = { resource: 'meta', type: player.metaPath.type, id: player.metaPath.id, extra: [] };
    const streamPath = { resource: 'stream', type: player.streamType, id: videoId, extra: [] };
    await core.dispatch({
      action: 'Load',
      args: { model: 'MetaDetails', args: { metaPath, streamPath, guessStream: false } },
    }, 'meta_details');
    return readStreams(player, videoId);
  };

  // Streams without a player link (external pages) are left out: the remote cannot play them.
  const playable = (entry) => entry.content?.type === 'Ready' ? entry.content.content.filter(playerLink) : [];

  const addonStatus = ({ content }) => {
    if (content?.type === 'Loading') return 'loading';
    const isEmpty = content?.type === 'Err' && content.content?.type === 'EmptyContent';
    return content?.type === 'Ready' || isEmpty ? 'ready' : 'error';
  };

  const listEpisodes = (player) => {
    if (player.metaLoading) return { error: 'unavailable' };
    return {
      series: {
        title: player.title,
        hasPrev: neighbour(player, -1) !== null,
        hasNext: neighbour(player, 1) !== null,
        episodes: player.episodes.map((v) => ({
          id: v.id,
          title: v.title || '',
          season: v.season,
          episode: v.episode,
          released: v.released || '',
          watched: v.watched === true,
          upcoming: v.upcoming === true,
          current: v.id === player.videoId,
        })),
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
    const player = await readPlayer();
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
