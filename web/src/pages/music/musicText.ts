import type { IntlShape } from 'react-intl';
import type { MusicAlbum, MusicDiscGap, MusicMix, MusicSelection, MusicSong, MusicSongRef } from '../../api';

export const refOf = ({ libraryId, itemId }: MusicSongRef): MusicSongRef => ({ libraryId, itemId });
export const songKey = ({ libraryId, itemId }: MusicSongRef): string => `${libraryId}|${itemId}`;

/** "42 min" or "1 h 12 min". */
export function lengthText(intl: IntlShape, ms: number): string {
  const minutes = Math.max(1, Math.round(ms / 60_000));
  return intl.formatMessage({ id: 'music.length' }, { hours: Math.floor(minutes / 60), minutes: minutes % 60 });
}

export function mixName(intl: IntlShape, { view, key = '' }: Pick<MusicMix, 'view' | 'key'>): string {
  if (view === 'genre') return key;
  if (view === 'decade') return intl.formatMessage({ id: 'music.decade' }, { year: key });
  switch (view) {
    case 'favourites':
    case 'recentlyAdded':
    case 'recentlyPlayed':
    case 'mostPlayed':
    case 'neverPlayed':
    case 'forgotten':
      return intl.formatMessage({ id: `music.mix.${view}` });
    default:
      return intl.formatMessage({ id: 'music.mix.allSongs' });
  }
}

/** The page of a mix, a genre or a decade. */
export function mixHref({ view, key = '' }: Pick<MusicMix, 'view' | 'key'>): string {
  if (view === 'genre') return `/music/genres/${encodeURIComponent(key)}`;
  if (view === 'decade') return `/music/decades/${encodeURIComponent(key)}`;
  return view === 'allSongs' ? '/music/songs' : `/music/mixes/${view}`;
}

export const albumHref = (id: string) => `/music/albums/${encodeURIComponent(id)}`;
export const artistHref = (id: string) => `/music/artists/${encodeURIComponent(id)}`;
export const playlistHref = (id: string) => `/music/playlists/${encodeURIComponent(id)}`;

export const albumSelection = ({ id }: Pick<MusicAlbum, 'id'>): MusicSelection => ({ view: 'album', key: id });

export function albumLine(intl: IntlShape, album: MusicAlbum): string {
  return album.artist || intl.formatMessage({ id: 'music.severalArtists' });
}

/** "Songs 3 and 7 are not there", with the disc where an album has several. */
export function gapLine(intl: IntlShape, { disc, trackNumbers }: MusicDiscGap): string {
  const songs = intl.formatMessage({ id: 'music.tidy.gap' }, { count: trackNumbers.length, numbers: intl.formatList(trackNumbers.map(String)) });
  return disc === undefined ? songs : `${intl.formatMessage({ id: 'music.disc' }, { number: disc })}: ${songs}`;
}

export const songLine = (song: MusicSong): string => [song.artist, song.album].filter(Boolean).join(' · ');

/** "FLAC", from the name of the file. */
export const fileKind = (song: MusicSong) => song.folderNames?.at(-1)?.match(/\.(\w{2,4})$/)?.[1]?.toUpperCase() ?? '';
