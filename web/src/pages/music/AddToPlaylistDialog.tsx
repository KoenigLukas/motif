import { useState } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { callApi, type MusicSelection, type Playlist } from '../../api';
import { Alert, Button, DialogFoot, DialogHead, DialogSurface, ErrorAlert, SkeletonList, TextField, useToast } from '../../components';
import { apiErrorTexts } from '../../errors';
import { PlaylistIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import { CoverMosaic } from './CoverMosaic';
import styles from './Music.module.css';
import { usePlaylists } from './usePlaylists';

/** The most songs that one call takes. */
const CALL_SONGS = 500;

/** A selection in parts that one call takes each. */
function partsOf(selection: MusicSelection): [MusicSelection, ...MusicSelection[]] {
  const { songs } = selection;
  if (!songs || songs.length <= CALL_SONGS) return [selection];
  const rest = Array.from({ length: Math.ceil(songs.length / CALL_SONGS) - 1 }, (_, part) => ({ ...selection, songs: songs.slice((part + 1) * CALL_SONGS, (part + 2) * CALL_SONGS) }));
  return [{ ...selection, songs: songs.slice(0, CALL_SONGS) }, ...rest];
}

export interface AddToPlaylistDialogProps {
  readonly selection: MusicSelection;
  /** What is added, for the message. */
  readonly name: string;
  readonly onClose: () => void;
  readonly onAdded: () => void;
}

/** Puts songs into one of the reader's playlists, or into a new one. */
export function AddToPlaylistDialog({ selection, name, onClose, onAdded }: AddToPlaylistDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const { addToast } = useToast();
  const { state, retry } = usePlaylists();
  const [newName, setNewName] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [isBusy, setIsBusy] = useState(false);

  const add = async (playlist: Playlist | null) => {
    if (!api || isBusy) return;
    setIsBusy(true);
    setError(null);
    const addSongs = (playlistId: string, part: MusicSelection) =>
      callApi(() => api.client.POST('/music/playlists/{playlistId}/songs', { params: { path: { playlistId } }, body: { selection: part } }));
    const [first, ...rest] = partsOf(selection);
    let result = playlist ? await addSongs(playlist.id, first) : await callApi(() => api.client.POST('/music/playlists', { body: { name: newName.trim(), selection: first } }));
    for (const part of rest) if (result.ok) result = await addSongs(result.data.id, part);
    setIsBusy(false);
    if (!result.ok) {
      setError(apiErrorTexts(intl, result.error).message);
      return;
    }
    addToast({ variant: 'success', title: intl.formatMessage({ id: 'music.addTo.done' }, { name, playlist: result.data.name }) });
    onAdded();
    onClose();
  };

  const own = state.status === 'ready' ? state.data.items.filter((playlist) => playlist.own && !playlist.rules) : [];
  return (
    <DialogSurface isOpen isDismissable onOpenChange={(isOpen) => !isOpen && onClose()}>
      <DialogHead title={intl.formatMessage({ id: 'music.addTo.title' })} onClose={onClose} />
      {error ? <Alert variant="danger" title={error} /> : null}
      {state.status === 'loading' ? <SkeletonList rows={3} statusText={intl.formatMessage({ id: 'music.loading' })} /> : null}
      {state.status === 'error' ? <ErrorAlert error={state.error} onRetry={retry} /> : null}
      {own.length > 0 ? (
        <ul className={styles.choices}>
          {own.map((playlist) => (
            <li key={playlist.id}>
              <RacButton className={styles.choice} onPress={() => void add(playlist)}>
                <CoverMosaic covers={playlist.covers} symbol={<PlaylistIcon />} />
                <span>{playlist.name}</span>
              </RacButton>
            </li>
          ))}
        </ul>
      ) : null}
      <form
        className={styles.newList}
        onSubmit={(event) => {
          event.preventDefault();
          if (newName.trim() !== '') void add(null);
        }}
      >
        <TextField label={intl.formatMessage({ id: 'music.playlist.newName' })} value={newName} onChange={setNewName} maxLength={100} />
        <DialogFoot>
          <Button variant="primary" type="submit" isDisabled={newName.trim() === ''} isPending={isBusy}>
            {intl.formatMessage({ id: 'music.playlist.create' })}
          </Button>
        </DialogFoot>
      </form>
    </DialogSurface>
  );
}
