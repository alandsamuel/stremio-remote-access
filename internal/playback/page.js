async ({op, value}) => {
  // Runs inside the Stremio page. Playback state and setters come from the app's own React hooks;
  // mpv messages are the fallback when an app update breaks that lookup.
  const OBSERVED = ['pause', 'time-pos', 'duration', 'volume', 'mute', 'paused-for-cache', 'aid', 'sid', 'track-list'];
  const SETTLE_MS = 1000;
  const EMBEDDED = 'EMBEDDED_', ADDON = 'addon_';

  const webview = window.chrome?.webview;
  // Lives on window, so a page reload clears it and the next call sets everything up again.
  const cache = window.__stremioRemotePlayback ??= {
    fiber: null, fullscreen: null, listening: false, observing: false, observed: null, settle: null, props: {}, languages: new Map(),
  };

  const send = (...args) => webview.postMessage(JSON.stringify({id: 0, type: 6, args}));
  const text = v => typeof v === 'string' ? v : '';
  const number = v => Number.isFinite(v) ? v : 0;
  const list = v => Array.isArray(v) ? v.filter(t => t && typeof t.id === 'string') : [];

  const onMessage = ({data}) => {
    if (typeof data !== 'string' || !(cache.observing || data.includes('win-visibility-changed'))) return;
    let args;
    try { args = JSON.parse(data).args; } catch { return; }
    if (!Array.isArray(args)) return;
    const [name, body] = args;
    if (name === 'win-visibility-changed') cache.fullscreen = body?.isFullscreen === true;
    if (name === 'mpv-event-ended') cache.props['time-pos'] = null;
    if (name === 'mpv-prop-change' && body) {
      cache.props[body.name] = body.data;
      if (body.name === OBSERVED.at(-1)) cache.settle?.();
    }
  };
  if (webview && !cache.listening) {
    webview.addEventListener('message', onMessage);
    cache.listening = true;
  }

  // Asks mpv for its current values once per page load; the last property answers last.
  const observe = () => cache.observed ??= new Promise(resolve => {
    cache.observing = true;
    cache.settle = resolve;
    setTimeout(resolve, SETTLE_MS);
    for (const name of OBSERVED) send('mpv-observe-prop', name);
  });

  // --- React lookup ---

  const reactRoot = () => {
    for (const element of [document.getElementById('app'), ...(document.body?.children ?? [])]) {
      const key = element && Object.keys(element).find(k => k.startsWith('__reactContainer$'));
      if (key) return element[key].stateNode?.current ?? element[key];
    }
    return null;
  };

  const readHooks = fiber => {
    const found = {fiber};
    for (let hook = fiber.memoizedState, i = 0; hook && typeof hook === 'object' && 'next' in hook && i < 400; hook = hook.next, i++) {
      let v = hook.memoizedState;
      if (Array.isArray(v) && v.length === 2 && Array.isArray(v[1])) v = v[0];
      if (v && typeof v === 'object' && 'current' in v) v = v.current;
      if (!v || typeof v !== 'object') continue;
      if (typeof v.setExtraSubtitlesTrack === 'function' && v.state) found.video = v;
      if (typeof v.onExtraSubtitlesTrackSelected === 'function') found.menu = v;
      if ('metaItem' in v && 'selected' in v) found.player = v;
    }
    return found;
  };

  // React keeps two copies of every fiber and swaps them. Following the cached path down from the
  // live root returns the copy on screen, or null once the player has been unmounted.
  const liveCopy = (fiber, root) => {
    const path = [];
    for (let f = fiber; f; f = f.return) path.push(f);
    const top = path.pop();
    if (!top || (top !== root && top !== root.alternate)) return null;
    let at = root;
    while (path.length) {
      const wanted = path.pop();
      let child = at.child;
      while (child && child !== wanted && child.alternate !== wanted) child = child.sibling;
      if (!child) return null;
      at = child;
    }
    return at;
  };

  const findHooks = root => {
    const live = cache.fiber && liveCopy(cache.fiber, root);
    let best = live && readHooks(live);
    if (!best?.video) {
      best = null;
      const stack = [root];
      while (stack.length) {
        const fiber = stack.pop();
        const found = readHooks(fiber);
        if (found.video && (found.menu || !best)) best = found;
        if (best?.menu) break;
        if (fiber.sibling) stack.push(fiber.sibling);
        if (fiber.child) stack.push(fiber.child);
      }
    }
    cache.fiber = best?.fiber ?? null;
    return best ?? {};
  };

  const isFullscreen = fiber => {
    // The app's fullscreen context is [active, request, exit, toggle, supported, setVideoElement].
    for (let c = fiber?.dependencies?.firstContext; c; c = c.next) {
      const v = c.memoizedValue;
      if (Array.isArray(v) && v.length === 6 && typeof v[0] === 'boolean' && typeof v[1] === 'function' && typeof v[3] === 'function') return v[0];
    }
    return cache.fullscreen === true;
  };

  // --- Tracks ---

  // Addon track IDs contain the addon URL, which can hold private keys. The phone gets a hash (cyrb53).
  const addonId = id => {
    let a = 0xdeadbeef, b = 0x41c6ce57;
    for (let i = 0; i < id.length; i++) {
      const c = id.charCodeAt(i);
      a = Math.imul(a ^ c, 2654435761);
      b = Math.imul(b ^ c, 1597334677);
    }
    a = Math.imul(a ^ (a >>> 16), 2246822507) ^ Math.imul(b ^ (b >>> 13), 3266489909);
    b = Math.imul(b ^ (b >>> 16), 2246822507) ^ Math.imul(a ^ (a >>> 13), 3266489909);
    return ADDON + (4294967296 * (2097151 & b) + (a >>> 0)).toString(36);
  };

  const languageName = lang => {
    if (!cache.languages.has(lang)) {
      let name = lang;
      try {
        name = new Intl.DisplayNames(['en'], {type: 'language'}).of(new Intl.Locale(lang.replaceAll('_', '-')).language) ?? lang;
      } catch {}
      cache.languages.set(lang, name);
    }
    return cache.languages.get(lang);
  };

  const describe = (track, id) => {
    const raw = text(track.lang), label = text(track.label);
    // The app writes "Track 1" or "local" when no language is declared, and uses the language or URL as a missing label.
    const lang = /^(track ?\d+|local)$/i.test(raw) ? '' : raw;
    return {
      id,
      lang,
      language: lang && languageName(lang),
      label: label === raw || /^(https?|blob):/i.test(label) ? '' : label,
      origin: text(track.origin),
    };
  };

  const mpvTracks = type => (Array.isArray(cache.props['track-list']) ? cache.props['track-list'] : [])
    .filter(t => t?.type === type)
    .map(t => ({id: EMBEDDED + t.id, lang: t.lang, label: t.title}));
  const mpvSelected = data => data && data !== 'no' ? EMBEDDED + data : null;

  // --- Reading ---

  const mpvState = () => {
    const p = cache.props;
    return {
      paused: p.pause, buffering: p['paused-for-cache'],
      time: number(p['time-pos']) * 1000, duration: number(p.duration) * 1000,
      volume: p.volume, muted: p.mute === true || p.mute === 'yes' || p.mute === 1,
      audioTracks: mpvTracks('audio'), selectedAudioTrackId: mpvSelected(p.aid),
      subtitlesTracks: mpvTracks('sub'), selectedSubtitlesTrackId: mpvSelected(p.sid),
    };
  };

  const corePlayer = async () => {
    try { return await window.core.getState('player'); } catch { return null; }
  };

  const root = reactRoot();
  const onPlayerRoute = /^#\/player(\/|\?|$)/.test(window.location.hash);
  const idle = root !== null && !onPlayerRoute;
  const hooks = root && !idle ? findHooks(root) : {};
  if (idle) cache.fiber = null;
  const {video, menu} = hooks;

  if (op === 'fullscreen') {
    if (!webview) return {status: 'unsupported'};
    send('win-set-visibility', {fullscreen: value});
    return {status: 'ok'};
  }
  if (idle) return {status: 'idle', fullscreen: isFullscreen()};
  if (!video) {
    if (!webview) return {status: 'unsupported'};
    await observe();
    if (typeof cache.props['time-pos'] !== 'number') return {status: 'idle', fullscreen: isFullscreen()};
  }
  const state = video ? video.state : mpvState();

  if (op === 'state') {
    const player = hooks.player ?? await corePlayer();
    const mark = (selected, id = t => t.id) => t => ({...describe(t, id(t)), selected: t.id === selected});
    return {
      status: 'ok',
      title: text(player?.title),
      videoId: text(player?.selected?.streamRequest?.path?.id),
      season: number(player?.seriesInfo?.season),
      episode: number(player?.seriesInfo?.episode),
      paused: state.paused === true,
      buffering: state.buffering === true || state.loaded === false,
      position: number(state.time) / 1000,
      duration: number(state.duration) / 1000,
      volume: number(state.volume),
      muted: state.muted === true,
      fullscreen: isFullscreen(hooks.fiber),
      audio: list(state.audioTracks).map(mark(state.selectedAudioTrackId)),
      embedded: list(state.subtitlesTracks).map(mark(state.selectedSubtitlesTrackId)),
      addon: list(state.extraSubtitlesTracks).map(mark(state.selectedExtraSubtitlesTrackId, t => addonId(t.id))),
    };
  }

  // --- Commands ---

  const apply = (setter, setterValue, prop, propValue) => {
    if (typeof video?.[setter] === 'function') video[setter](setterValue);
    else if (webview) send('mpv-set-prop', [prop, propValue]);
    else return {status: 'unsupported'};
    return {status: 'ok'};
  };

  // Saves a choice the way the app does. The track has already changed, so a failure here is not an error.
  const remember = async change => {
    const player = await corePlayer();
    if (!player) return;
    try {
      await window.core.dispatch({
        action: 'Player',
        args: {action: 'StreamStateChanged', args: {state: {...player.streamState, ...change}}},
      }, 'player');
    } catch {}
  };
  const saved = track => {
    const {lang} = describe(track, track.id);
    return {id: track.id, ...(lang ? {language: lang} : {})};
  };
  const mpvId = track => track.id.replace(EMBEDDED, '');

  switch (op) {
    case 'pause':
      return apply('setPaused', value, 'pause', value);
    case 'seek': {
      const duration = number(state.duration), target = Math.round(value * 1000);
      const ms = duration > 0 ? Math.min(target, duration) : target;
      return apply('setTime', ms, 'time-pos', ms / 1000);
    }
    case 'volume':
      return apply('setVolume', value, 'volume', value);
    case 'mute':
      // mpv never reports mute back, so the fallback keeps the last value sent.
      cache.props.mute = value;
      return apply('setMuted', value, 'mute', value ? 'yes' : 'no');
    case 'audio': {
      const track = list(state.audioTracks).find(t => t.id === value);
      if (!track) return {status: 'invalid'};
      const result = apply('setAudioTrack', track.id, 'aid', mpvId(track));
      if (result.status === 'ok') await remember({audioTrack: saved(track)});
      return result;
    }
    case 'subtitle': {
      const embedded = value === '' ? null : list(state.subtitlesTracks).find(t => t.id === value);
      if (embedded !== undefined) {
        // The app's handlers take the track object, or null for off, and remember the choice themselves.
        if (typeof menu?.onSubtitlesTrackSelected === 'function') {
          menu.onSubtitlesTrackSelected(embedded);
          return {status: 'ok'};
        }
        const result = apply('setSubtitlesTrack', embedded?.id ?? null, 'sid', embedded ? mpvId(embedded) : 'no');
        if (result.status === 'ok') {
          await remember(embedded ? {subtitleTrack: {...saved(embedded), embedded: true}, subtitlesEnabled: true} : {subtitlesEnabled: false});
        }
        return result;
      }
      if (!video) return {status: value.startsWith(ADDON) ? 'unsupported' : 'invalid'};
      // The menu's copy of a track also carries its sync offset, so it goes first.
      const addon = [...list(menu?.extraSubtitlesTracks), ...list(state.extraSubtitlesTracks)].find(t => addonId(t.id) === value);
      if (!addon) return {status: 'invalid'};
      if (!menu) return {status: 'unsupported'};
      menu.onExtraSubtitlesTrackSelected(addon);
      return {status: 'ok'};
    }
  }
  return {status: 'invalid'};
}
