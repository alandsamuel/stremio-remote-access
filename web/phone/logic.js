/** Pure helpers for the phone remote (unit-tested). */

/** Codes that appear in media files but are not real language tags. */
const LANG_ALIASES = { pob: 'pt-BR', spn: 'es', und: '' };

const languageNames = new Intl.DisplayNames(['en'], {
  type: 'language',
  languageDisplay: 'standard',
});

/** Readable language, with the country when declared: "Portuguese (Brazil)". */
export function formatLanguageName(lang) {
  const raw = String(lang ?? '').trim().replace(/_/g, '-');
  const tag = LANG_ALIASES[raw.toLowerCase()] ?? raw;
  if (!tag) return '';
  try {
    return languageNames.of(tag);
  } catch {
    return tag;
  }
}

/** Language name plus the track's own label when the label says something more. */
export function formatTrackName(track) {
  const label = String(track.label ?? '').trim();
  const name = formatLanguageName(track.lang);
  if (!name) return label || 'Unknown';
  if (!label || name.toLowerCase().includes(label.toLowerCase())) return name;
  if (label.toLowerCase().includes(name.toLowerCase())) return label;
  if (formatLanguageName(label) === name) return name;
  return `${name} (${label})`;
}

export function formatTime(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return '0:00';
  const total = Math.floor(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const ss = String(total % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/** Position after skipping delta seconds, kept inside the video. */
export function clampSeek(position, duration, delta) {
  const next = Math.max(0, position + delta);
  return duration > 0 ? Math.min(duration, next) : next;
}

/** "S1 E2", "Special 3", or "" for a movie. */
export function episodeTag(season, episode) {
  if (!season && !episode) return '';
  return season === 0 ? `Special ${episode}` : `S${season} E${episode}`;
}

/** Seasons in the order the app lists them. */
export function groupEpisodesBySeason(episodes) {
  const groups = new Map();
  for (const ep of episodes) {
    if (!groups.has(ep.season)) groups.set(ep.season, []);
    groups.get(ep.season).push(ep);
  }
  return [...groups].map(([season, list]) => ({
    title: season === 0 ? 'Specials' : `Season ${season}`,
    episodes: list,
  }));
}

/** The season to show first: the playing one, else the first with something new to watch. */
export function firstOpenSeason(groups) {
  return (
    groups.find((group) => group.episodes.some((ep) => ep.current)) ??
    groups.find((group) => group.episodes.some((ep) => !ep.watched && !ep.upcoming && ep.season !== 0)) ??
    groups[0]
  );
}

/** Pairing secret from "#pair=SECRET", or null. */
export function parsePairFromHash(hash) {
  return new URLSearchParams(hash.replace(/^#/, '')).get('pair') || null;
}

export function mapApiError(status, message) {
  if (status === 401) return 'Session expired. Pair this phone again.';
  if (status === 404) return 'Stremio does not have this right now.';
  if (status === 409) {
    return 'Stremio was opened without remote control. Restarting it stops anything playing on the PC.';
  }
  if (status === 429) return 'Too many attempts. Wait a few minutes and try again.';
  if (status === 501) return 'Not supported by this Stremio version.';
  if (status === 503) return 'Stremio is not reachable. It may be closed on the PC.';
  return message || `Request failed (${status}).`;
}
