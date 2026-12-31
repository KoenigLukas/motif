import { useIntl } from 'react-intl';
import type { MusicSong } from '../../api';
import { DialogHead, DialogSurface, formatBytes, formatClock, KeyValueList } from '../../components';
import { formatIsoDate } from '../shared/format';
import { fileKind } from './musicText';
import { useMusicSong } from './useMusicSong';

/** What motif knows of a song and of its file: how good it is and where it lies. */
export function SongDialog({ song, onClose }: { readonly song: MusicSong; readonly onClose: () => void }) {
  const intl = useIntl();
  const read = useMusicSong(song.libraryId, song.itemId);
  const { artist, album, genre, year, trackNumber, durationMs, sizeBytes, folderNames, plays, addedAt } = read ?? song;
  const rate = sizeBytes && durationMs ? intl.formatMessage({ id: 'music.about.rate' }, { rate: Math.round((sizeBytes * 8) / durationMs) }) : '';
  // The lists do not say it; its lines are there from the start, so nothing moves.
  const later = read ? '' : '…';
  const entries: readonly (readonly [string, string | number | undefined])[] = [
    [intl.formatMessage({ id: 'music.field.artist' }), artist],
    [intl.formatMessage({ id: 'music.field.album' }), album && trackNumber ? intl.formatMessage({ id: 'music.about.number' }, { album, number: trackNumber }) : album],
    [intl.formatMessage({ id: 'music.field.genre' }), genre],
    [intl.formatMessage({ id: 'music.field.year' }), year],
    [intl.formatMessage({ id: 'music.about.length' }), durationMs && formatClock(durationMs)],
    [intl.formatMessage({ id: 'music.about.quality' }), [read && fileKind(read), rate, sizeBytes ? formatBytes(intl, sizeBytes) : ''].filter(Boolean).map((part) => part!.replaceAll(' ', '\u00a0')).join(' · ') || later],
    [intl.formatMessage({ id: 'music.about.file' }), folderNames?.join(' / ') ?? later],
    [intl.formatMessage({ id: 'music.about.added' }), formatIsoDate(intl, addedAt)],
    [intl.formatMessage({ id: 'music.about.heard' }), intl.formatMessage({ id: 'music.listening.times' }, { count: plays })],
  ];
  return (
    <DialogSurface isOpen isDismissable onOpenChange={(isOpen) => !isOpen && onClose()}>
      <DialogHead title={song.title} onClose={onClose} />
      <KeyValueList items={entries.flatMap(([label, value]) => (value ? [{ label, value: String(value) }] : []))} />
    </DialogSurface>
  );
}
