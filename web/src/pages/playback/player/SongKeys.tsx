import { useState } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type MusicSelection, type MusicSong, type PlaybackSession } from '../../../api';
import { IconButton, RowMenu, useErrorToast } from '../../../components';
import { HeartIcon } from '../../../icons/library';
import { useSession } from '../../../session/SessionContext';
import { useCurrentSong } from '../../library-files/useCurrentSong';
import { AddToPlaylistDialog } from '../../music/AddToPlaylistDialog';
import { albumHref, artistHref, refOf } from '../../music/musicText';
import { SongDialog } from '../../music/SongDialog';
import { useFavourites } from '../../music/useFavourites';
import { useMusicSong } from '../../music/useMusicSong';
import styles from './SongKeys.module.css';

function Keys({ song, isFavourite, onFavourite, onAdd, onAddQueue, onAbout }: {
  readonly song: MusicSong;
  readonly isFavourite: boolean;
  readonly onFavourite: (favourite: boolean) => void;
  readonly onAdd: () => void;
  readonly onAddQueue: () => void;
  readonly onAbout: () => void;
}) {
  const intl = useIntl();
  const navigate = useNavigate();
  const actions: Readonly<Record<string, () => void>> = {
    add: onAdd,
    queue: onAddQueue,
    album: () => void navigate(albumHref(song.albumId)),
    artist: () => void navigate(artistHref(song.artistId)),
    about: onAbout,
  };
  return (
    <span className={styles.keys}>
      <IconButton
        variant="quiet"
        className={styles.heart}
        aria-label={intl.formatMessage({ id: 'music.heart' }, { name: song.title })}
        aria-pressed={isFavourite}
        onPress={() => onFavourite(!isFavourite)}
      >
        <HeartIcon size="md" />
      </IconButton>
      <RowMenu
        label={intl.formatMessage({ id: 'playback.song.more' }, { name: song.title })}
        items={[
          { id: 'add', label: intl.formatMessage({ id: 'music.addTo.action' }) },
          { id: 'queue', label: intl.formatMessage({ id: 'playback.song.addQueue' }) },
          ...(song.albumId ? [{ id: 'album', label: intl.formatMessage({ id: 'music.toAlbum' }), separatorBefore: true }] : []),
          ...(song.artist ? [{ id: 'artist', label: intl.formatMessage({ id: 'music.toArtist' }), separatorBefore: !song.albumId }] : []),
          { id: 'about', label: intl.formatMessage({ id: 'music.about.action' }), separatorBefore: true },
        ]}
        onAction={(id) => actions[id]?.()}
      />
    </span>
  );
}

/** The keys of the song that plays: its heart, its album and artist, and playlists for it or for the whole queue. An open dialog stays when the next song comes. */
export function SongKeys({ session }: { readonly session: PlaybackSession }) {
  const intl = useIntl();
  const { api } = useSession();
  const current = useCurrentSong(session, true);
  const song = useMusicSong(current?.libraryId, current?.itemId);
  const [adding, setAdding] = useState<{ readonly selection: MusicSelection; readonly name: string } | null>(null);
  const [about, setAbout] = useState<MusicSong | null>(null);
  const { isFavourite, setFavourite } = useFavourites();
  const failed = useErrorToast();

  const addQueue = () => {
    if (!api) return;
    void callApi(() => api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId: session.id } } })).then((result) => {
      if (result.ok) setAdding({ selection: { view: 'songs', songs: result.data.items.map(refOf) }, name: intl.formatMessage({ id: 'playback.queue.heading' }) });
      else failed(result.error);
    });
  };
  return (
    <>
      {song ? <Keys song={song} isFavourite={isFavourite(song)} onFavourite={(next) => setFavourite([song], next)} onAdd={() => setAdding({ selection: { view: 'songs', songs: [refOf(song)] }, name: song.title })} onAddQueue={addQueue} onAbout={() => setAbout(song)} /> : null}
      {adding ? <AddToPlaylistDialog selection={adding.selection} name={adding.name} onClose={() => setAdding(null)} onAdded={() => undefined} /> : null}
      {about ? <SongDialog song={about} onClose={() => setAbout(null)} /> : null}
    </>
  );
}
