import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  clampSeek,
  episodeTag,
  firstOpenSeason,
  formatLanguageName,
  formatTime,
  formatTrackName,
  groupEpisodesBySeason,
  mapApiError,
  parsePairFromHash,
} from './logic.js';

test('language names are readable and include the country', () => {
  const cases = {
    en: 'English',
    eng: 'English',
    jpn: 'Japanese',
    ger: 'German',
    fre: 'French',
    spn: 'Spanish',
    pob: 'Portuguese (Brazil)',
    'pt-BR': 'Portuguese (Brazil)',
    pt_br: 'Portuguese (Brazil)',
    'es-419': 'Spanish (Latin America)',
    und: '',
    '': '',
    'not a language': 'not a language',
  };
  for (const [lang, want] of Object.entries(cases)) {
    assert.equal(formatLanguageName(lang), want, lang);
  }
  assert.equal(formatLanguageName(undefined), '');
});

test('track names keep labels that add information and drop repeats', () => {
  const cases = [
    ['eng', '', 'English'],
    ['eng', 'English', 'English'],
    ['eng', 'eng', 'English'],
    ['eng', 'English (SDH)', 'English (SDH)'],
    ['eng', 'Signs & Songs', 'English (Signs & Songs)'],
    ['eng', 'English Dub', 'English Dub'],
    ['ger', 'Surround 5.1', 'German (Surround 5.1)'],
    ['pt-BR', 'Portuguese', 'Portuguese (Brazil)'],
    ['', 'Commentary', 'Commentary'],
    ['', '', 'Unknown'],
  ];
  for (const [lang, label, want] of cases) {
    assert.equal(formatTrackName({ lang, label }), want);
  }
});

test('time', () => {
  assert.equal(formatTime(0), '0:00');
  assert.equal(formatTime(65), '1:05');
  assert.equal(formatTime(3661), '1:01:01');
  assert.equal(formatTime(Number.NaN), '0:00');
});

test('skipping stays inside the video', () => {
  assert.equal(clampSeek(10, 100, 30), 40);
  assert.equal(clampSeek(95, 100, 30), 100);
  assert.equal(clampSeek(5, 100, -10), 0);
  assert.equal(clampSeek(5, 0, 30), 35);
});

test('episode tags', () => {
  assert.equal(episodeTag(1, 2), 'S1 E2');
  assert.equal(episodeTag(0, 3), 'Special 3');
  assert.equal(episodeTag(0, 0), '');
});

test('episodes are grouped by season in list order', () => {
  const groups = groupEpisodesBySeason([
    { id: '1', season: 1 },
    { id: '2', season: 0 },
    { id: '3', season: 1 },
  ]);
  assert.deepEqual(
    groups.map((g) => [g.title, g.episodes.map((e) => e.id)]),
    [
      ['Season 1', ['1', '3']],
      ['Specials', ['2']],
    ],
  );
  assert.deepEqual(groupEpisodesBySeason([]), []);
});

test('the playing season opens first, then the first with something new', () => {
  const season = (number, ...episodes) => ({ title: String(number), episodes: episodes.map((ep) => ({ season: number, ...ep })) });
  const special = season(0, {});
  const watched = season(1, { watched: true });
  const fresh = season(2, { watched: true }, {});
  const playing = season(3, { current: true });
  const upcoming = season(4, { upcoming: true });
  assert.equal(firstOpenSeason([special, watched, fresh, playing]), playing);
  assert.equal(firstOpenSeason([special, watched, fresh]), fresh);
  assert.equal(firstOpenSeason([watched, upcoming]), watched);
});

test('pairing secret from the link', () => {
  assert.equal(parsePairFromHash('#pair=abc123'), 'abc123');
  assert.equal(parsePairFromHash('#x=1&pair=abc'), 'abc');
  assert.equal(parsePairFromHash('#pair='), null);
  assert.equal(parsePairFromHash(''), null);
});

test('API errors', () => {
  assert.match(mapApiError(401, 'x'), /pair/i);
  assert.match(mapApiError(409, ''), /restarting it stops/i);
  assert.match(mapApiError(429, ''), /too many/i);
  assert.match(mapApiError(501, ''), /not supported/i);
  assert.match(mapApiError(503, ''), /not reachable/i);
  assert.equal(mapApiError(500, 'boom'), 'boom');
  assert.equal(mapApiError(500, ''), 'Request failed (500).');
});
