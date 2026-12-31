import { useEffect, useMemo, useRef } from 'react';
import { useIntl } from 'react-intl';
import type { Playlist } from '../../api';
import { Button, CoverTile, ErrorAlert, SkeletonList, SongGrid } from '../../components';
import { PlaylistIcon } from '../../icons/library';
import { AppendFoot, type AppendFootChoice } from '../libraries';
import { CoverMosaic, End } from '../music';
import { refOf, songKey } from '../music/musicText';
import { useMusicSongs } from '../music/useMusicSongs';
import styles from './FileAppend.module.css';
import type { AppendMusic } from './FileAppendQueue';

/** A song of a playlist, or the playlist with all its songs. */
export interface PlaylistChoice extends AppendFootChoice {
  readonly itemId: string;
  readonly music: AppendMusic;
}

/** The playlists as covers, above the folders of the append dialog. */
export function PlaylistTiles({ playlists, onOpen }: { readonly playlists: readonly Playlist[]; readonly onOpen: (playlist: Playlist) => void }) {
  const intl = useIntl();
  const title = intl.formatMessage({ id: 'music.tab.playlists' });
  return (
    <>
      <h4 className={styles.part}>{title}</h4>
      <div role="group" aria-label={title} className={styles.tiles}>
        {playlists.map((playlist) => (
          <CoverTile
            key={playlist.id}
            libraryId=""
            name={playlist.name}
            {...(playlist.own ? {} : { second: playlist.ownerName })}
            art={<CoverMosaic covers={playlist.covers} symbol={<PlaylistIcon />} />}
            onOpen={() => onOpen(playlist)}
          />
        ))}
      </div>
    </>
  );
}

export interface AppendPlaylistProps {
  readonly playlist: Playlist;
  /** The `songKey` of the picked song. */
  readonly picked: string | null;
  readonly isPending: boolean;
  readonly statusMessage: string;
  readonly onPick: (id: string | null) => void;
  readonly onAdd: (choice: PlaylistChoice) => void;
  readonly onBack: () => void;
  readonly onDone: () => void;
}

/** One playlist in the append dialog: pick a song of it, or add all of them (QU-11). */
export function AppendPlaylist({ playlist, picked, isPending, statusMessage, onPick, onAdd, onBack, onDone }: AppendPlaylistProps) {
  const intl = useIntl();
  const { state, retry, more } = useMusicSongs({ view: 'playlist', key: playlist.id });
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  const items = state.status === 'ready' ? state.data.items : undefined;
  const rows = useMemo(
    () =>
      items?.map((song) => ({
        itemId: songKey(song),
        libraryId: song.libraryId,
        name: song.title,
        type: 'file' as const,
        title: song.title,
        artist: song.artist,
        ...(song.coverItemId ? { coverItemId: song.coverItemId } : {}),
      })),
    [items],
  );
  const song = items?.find((each) => songKey(each) === picked);
  return (
    <div className={styles.pane}>
      <div className={styles.scroll} data-pane-scroll="">
        <div className={styles.top}>
          <Button variant="quiet" onPress={onBack}>
            <span aria-hidden="true">‹</span> {intl.formatMessage({ id: 'playback.append.start' })}
          </Button>
          <h3 ref={heading} tabIndex={-1} className={styles.part}>
            {playlist.name}
          </h3>
        </div>
        {state.status === 'loading' ? <SkeletonList rows={6} statusText={intl.formatMessage({ id: 'music.loading' })} onRetry={retry} /> : null}
        {state.status === 'error' ? <ErrorAlert error={state.error} onRetry={retry} fills /> : null}
        {rows ? (
          <>
            <SongGrid label={intl.formatMessage({ id: 'components.library.listLabel' }, { name: playlist.name })} songs={rows} selectedId={picked} onSelect={isPending ? undefined : onPick} />
            <End onReached={more} />
          </>
        ) : null}
      </div>
      <AppendFoot<PlaylistChoice>
        statusMessage={statusMessage}
        option={null}
        isPending={isPending}
        file={song ? { kind: 'file', name: song.title, itemId: songKey(song), music: { kind: 'music', selection: { view: 'songs', songs: [refOf(song)] } } } : null}
        folder={{ kind: 'folder', name: playlist.name, itemId: playlist.id, music: { kind: 'music', selection: { view: 'playlist', key: playlist.id } } }}
        onAdd={onAdd}
        onDone={onDone}
      />
    </div>
  );
}
