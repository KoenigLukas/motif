import { type ReactNode, useState } from 'react';
import { FileTrigger } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { Link as RouterLink } from 'react-router';
import { type ApiResult, callApi, noClient, type MusicAlbum, type MusicProposal, type MusicSong, type MusicSpelling, type MusicTidy, uploadLibraryFile } from '../../api';
import { Button, ConfirmDialog, CoverImage, EmptyState, formatBytes, formatClock, Pane, useErrorToast, useToast } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { RefreshIcon, TrashIcon } from '../../icons';
import { CheckIcon, DiscIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import { DeleteEntryDialog } from '../library-files/DeleteEntryDialog';
import { coverPicture } from './coverPicture';
import styles from './Music.module.css';
import { useMusic } from './musicContext';
import { useRename } from './useRename';
import { useSaved } from './useSaved';
import { albumHref, albumLine, fileKind, gapLine, refOf, songKey, songLine } from './musicText';
import { useMusicRead } from './useMusicData';
import { LoadedMusic } from './Views';

/** "3. Dawn · Orbit · Far Out · 2019": only what the song lacks. */
function proposalLine({ trackNumber, title, artist, album, year }: MusicProposal): string {
  return [title && trackNumber ? `${trackNumber}. ${title}` : title, artist, album, year].filter(Boolean).join(' · ');
}

const groupKey = (group: readonly MusicSong[]) => group.map(songKey).join('|');
const HIDDEN = 'hidden';

/** One kind of thing to put in order, with what puts all of it in order at once. */
function Section({ title, action, note, left, children }: { readonly title: string; readonly action?: ReactNode; readonly note?: string; /** How many are not shown. */ readonly left: number; readonly children: ReactNode }) {
  const intl = useIntl();
  return (
    <Pane as="section" className={styles.songsPane} aria-label={title}>
      <div className={styles.shelfHead}>
        <h2 className={styles.paneHeading}>{title}</h2>
        {action}
      </div>
      {note ? <p className={styles.note}>{note}</p> : null}
      {children}
      {left > 0 ? <p className={styles.note}>{intl.formatMessage({ id: 'music.tidy.more' }, { count: left })}</p> : null}
    </Pane>
  );
}

function AlbumRow({ album, line, children }: { readonly album: MusicAlbum; readonly line?: string; readonly children?: ReactNode }) {
  const intl = useIntl();
  return (
    <li className={styles.tidyRow}>
      <CoverImage libraryId={album.libraryId} itemId={album.coverItemId} size={40} fallback={<DiscIcon />} />
      <span className={styles.tidyWords}>
        <RouterLink to={albumHref(album.id)} className={styles.tidyTitle}>{album.title}</RouterLink>
        <span className={styles.tidyLine}>{albumLine(intl, album)}</span>
        {line ? <span className={styles.tidyLine}>{line}</span> : null}
      </span>
      {children}
    </li>
  );
}

/** What a manager can put in order: songs without details, the same song twice, names in several spellings, albums without a cover or with gaps, broken, missing and hidden files. */
export function TidyView() {
  const intl = useIntl();
  const { api } = useSession();
  const { addToast } = useToast();
  const failed = useErrorToast();
  const { correct, libraries, managed, changed } = useMusic();
  const { state, retry } = useMusicRead<MusicTidy>('tidy', async (signal) => (api ? callApi(() => api.client.GET('/music/tidy', { signal })) : noClient()));
  const [deleting, setDeleting] = useState<MusicSong | null>(null);
  const [error, setError] = useState<NormalizedApiError | null>(null);
  const [isBusy, setIsBusy] = useState(false);

  const canWrite = (libraryId: string) => libraries.some(({ id, canUpload, rights }) => id === libraryId && canUpload && rights.manage);
  const canDelete = (song: MusicSong) => canWrite(song.libraryId);
  // The list leaves an album out once the server has looked at its folder; its key goes at once.
  const [given, setGiven] = useState<ReadonlySet<string>>(new Set());
  const giveCover = async (album: MusicAlbum, file: File) => {
    if (!api) return;
    const picture = await coverPicture(file);
    if (picture === null) {
      addToast({ variant: 'danger', title: intl.formatMessage({ id: 'music.tidy.noPicture' }, { name: file.name }) });
      return;
    }
    setGiven((held) => new Set([...held, album.id]));
    const result = await uploadLibraryFile(album.libraryId, album.folderId, picture, { refresh: api.refreshSingleFlight, wasRenewedSince: api.wasRenewedSince });
    if (result.ok) {
      addToast({ variant: 'success', title: intl.formatMessage({ id: 'music.tidy.coverGiven' }, { name: album.title }) });
      changed();
      return;
    }
    setGiven((held) => new Set([...held].filter((id) => id !== album.id)));
    failed(result.error);
  };
  const [forgetting, setForgetting] = useState<number | null>(null);
  const forget = () => {
    if (!api) return;
    setIsBusy(true);
    setError(null);
    void callApi(() => api.client.DELETE('/music/missing')).then((result) => {
      setIsBusy(false);
      if (!result.ok) {
        setError(result.error);
        return;
      }
      setForgetting(null);
      changed();
    });
  };
  const look = async () => {
    if (!api) return;
    const result = await callApi(() => api.client.POST('/music/rescan'));
    if (result.ok) addToast({ variant: 'success', title: intl.formatMessage({ id: 'music.tidy.looking' }) });
    else failed(result.error);
  };
  const where = (song: MusicSong) => {
    const library = libraries.find(({ id }) => id === song.libraryId)?.name ?? '';
    return [library, ...(song.folderNames ?? [])].join(' / ');
  };
  // Corrections stay in motif, so a library that cannot be written takes them too. As with the covers: a song goes once the server has read it again, its offer at once.
  const [taken, setTaken] = useState<ReadonlySet<string>>(new Set());
  const offered = (song: MusicSong) => (song.proposal && managed.has(song.libraryId) && !taken.has(songKey(song)) ? song.proposal : undefined);
  const saved = useSaved(changed);
  const take = async (songs: readonly MusicSong[]) => {
    if (!api) return;
    const keys = songs.map(songKey);
    setTaken((held) => new Set([...held, ...keys]));
    const result = await callApi(() => api.client.PUT('/music/tags/each', { body: { changes: songs.map((song) => ({ songs: [refOf(song)], ...song.proposal })) } }));
    if (result.ok) {
      saved(intl.formatMessage({ id: 'music.correct.saved' }, { count: songs.length }), () => setTaken((held) => new Set([...held].filter((key) => !keys.includes(key)))));
      changed();
      return;
    }
    setTaken((held) => new Set([...held].filter((key) => !keys.includes(key))));
    failed(result.error);
  };
  // A hidden copy leaves the lists, its file stays. Both have to be in one library: not everyone may see the other.
  const [settled, setSettled] = useState<ReadonlySet<string>>(new Set());
  const canKeep = (group: readonly MusicSong[]) => managed.has(group[0]!.libraryId) && group.every(({ libraryId }) => libraryId === group[0]!.libraryId);
  // The same song on an album and on a "Best of" is no mistake, so only copies in one album are put in order together.
  const isPlainCopy = (group: readonly MusicSong[]) => canKeep(group) && group.every(({ albumId }) => albumId === group[0]!.albumId);
  // The larger file sounds better; of equal ones the copy with a cover lies where it belongs.
  const worth = (song: MusicSong) => (song.sizeBytes ?? 0) + (song.coverItemId ? 0.5 : 0);
  const best = (group: readonly MusicSong[]) => group.reduce((held, song) => (worth(song) > worth(held) ? song : held));
  const copies = async (keys: readonly string[], send: () => ApiResult<unknown> | Promise<ApiResult<unknown>>) => {
    // What was shown again before may be hidden once more.
    setSettled((held) => new Set([...[...held].filter((key) => key !== HIDDEN), ...keys]));
    const result = await send();
    if (result.ok) {
      changed();
      return;
    }
    setSettled((held) => new Set([...held].filter((key) => !keys.includes(key))));
    failed(result.error);
  };
  const keep = (groups: readonly (readonly MusicSong[])[], chosen: (group: readonly MusicSong[]) => MusicSong) =>
    copies(groups.map(groupKey), () =>
      api
        ? callApi(() =>
            api.client.PUT('/music/copies', {
              body: { groups: groups.map((group) => ({ libraryId: group[0]!.libraryId, keep: chosen(group).itemId, copies: group.filter((song) => song !== chosen(group)).map(({ itemId }) => itemId) })) },
            }),
          )
        : noClient(),
    );
  const showCopies = () => {
    setSettled(new Set());
    return copies([HIDDEN], () => (api ? callApi(() => api.client.DELETE('/music/copies')) : noClient()));
  };
  const rename = useRename();
  const [joined, setJoined] = useState<ReadonlySet<string>>(new Set());
  const spellingKey = ({ kind, names }: MusicSpelling) => `${kind}${names.map(({ name }) => name).join('/')}`;
  const join = async (spelling: MusicSpelling, name: string) => {
    const key = spellingKey(spelling);
    setJoined((held) => new Set([...held, key]));
    const back = () => setJoined((held) => new Set([...held].filter((each) => each !== key)));
    const result = await rename(spelling.kind, spelling.names.map((each) => each.name).filter((each) => each !== name), name, back);
    if (result.ok) return;
    back();
    failed(result.error);
  };
  const rows = (songs: readonly MusicSong[], offers: 'correct' | 'delete' | 'none', group = false) => (
    <ul className={styles.tidyRows}>
      {songs.map((song) => (
        <li key={songKey(song)} className={styles.tidyRow}>
          <CoverImage libraryId={song.libraryId} itemId={song.coverItemId} size={40} />
          <span className={styles.tidyWords}>
            <span className={styles.tidyTitle}>{song.title}</span>
            <span className={styles.tidyLine}>{[songLine(song), song.durationMs ? formatClock(song.durationMs) : '', offers === 'delete' ? fileKind(song) : '', offers === 'delete' && song.sizeBytes ? formatBytes(intl, song.sizeBytes) : ''].filter(Boolean).join(' · ')}</span>
            <span className={styles.tidyLine}>{where(song)}</span>
            {offers === 'correct' && offered(song) ? (
              <span className={styles.tidyOffer}>{intl.formatMessage({ id: 'music.tidy.fromName' }, { details: proposalLine(offered(song)!) })}</span>
            ) : null}
          </span>
          {offers === 'correct' && offered(song) ? (
            <Button variant="onPane" aria-label={intl.formatMessage({ id: 'music.tidy.takeFor' }, { name: song.title })} onPress={() => void take([song])}>
              {intl.formatMessage({ id: 'music.tidy.take' })}
            </Button>
          ) : null}
          {offers === 'correct' ? (
            <Button variant="onPane" onPress={() => correct([song])}>
              {intl.formatMessage({ id: 'music.correct.short' })}
            </Button>
          ) : null}
          {group && canKeep(songs) ? (
            <Button variant="onPane" aria-label={intl.formatMessage({ id: 'music.tidy.keepItem' }, { name: where(song) })} onPress={() => void keep([songs], () => song)}>
              {intl.formatMessage({ id: 'music.tidy.keep' })}
            </Button>
          ) : null}
          {offers === 'delete' && canDelete(song) ? (
            <Button variant="quiet" aria-label={intl.formatMessage({ id: 'libraries.files.deleteItem' }, { name: where(song) })} onPress={() => setDeleting(song)}>
              <TrashIcon size="sm" />
              {intl.formatMessage({ id: 'common.action.delete' })}
            </Button>
          ) : null}
        </li>
      ))}
    </ul>
  );
  const twice = (tidy: MusicTidy) => tidy.duplicates.filter((group) => !settled.has(groupKey(group)));

  return (
    <>
      <div className={styles.bar}>
        <RouterLink to="/libraries" className={styles.quietLink}>{intl.formatMessage({ id: 'music.tidy.files' })}</RouterLink>
        <Button variant="secondary" onPress={() => void look()}>
          <RefreshIcon size="sm" />
          {intl.formatMessage({ id: 'music.tidy.look' })}
        </Button>
      </div>
      <LoadedMusic
        state={state}
        retry={retry}
        isEmpty={(tidy) => tidy.spellingsTotal + tidy.untaggedTotal + tidy.coverlessTotal + tidy.duplicatesTotal + tidy.unplayableTotal + tidy.missingTotal + tidy.copiesTotal + tidy.gapsTotal === 0}
        empty={<EmptyState icon={<CheckIcon />} title={intl.formatMessage({ id: 'music.tidy.clean' })} />}
      >
        {(tidy) => (
          <>
            {twice(tidy).length > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.duplicates' }, { count: tidy.duplicatesTotal })}
                action={twice(tidy).filter(isPlainCopy).length > 1 ? (
                    <Button variant="onPane" onPress={() => void keep(twice(tidy).filter(isPlainCopy), best)}>
                      {intl.formatMessage({ id: 'music.tidy.keepBest' }, { count: twice(tidy).filter(isPlainCopy).length })}
                    </Button>
                  ) : null}
                left={tidy.duplicatesTotal - tidy.duplicates.length}
              >
                {twice(tidy).map((group) => (
                  <div key={groupKey(group)} className={styles.tidyGroup}>{rows(group, 'delete', true)}</div>
                ))}
              </Section>
            ) : null}
            {tidy.spellings.some((each) => !joined.has(spellingKey(each))) ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.spellings' }, { count: tidy.spellingsTotal })}
                left={tidy.spellingsTotal - tidy.spellings.length}
              >
                {tidy.spellings
                  .filter((each) => !joined.has(spellingKey(each)))
                  .map((spelling) => (
                    <ul key={spellingKey(spelling)} className={`${styles.tidyRows} ${styles.tidyGroup}`}>
                      {spelling.names.map(({ name, songs }) => (
                        <li key={name} className={styles.tidyRow}>
                          <span className={styles.tidyWords}>
                            <span className={styles.tidyTitle}>{name}</span>
                            <span className={styles.tidyLine}>
                              {intl.formatMessage({ id: spelling.kind === 'artist' ? 'music.kind.artist' : 'music.kind.genre' })} · {intl.formatMessage({ id: 'music.rules.songs' }, { count: songs })}
                            </span>
                          </span>
                          <Button variant="onPane" aria-label={intl.formatMessage({ id: 'music.tidy.useNameFor' }, { name })} onPress={() => void join(spelling, name)}>
                            {intl.formatMessage({ id: 'music.tidy.useName' })}
                          </Button>
                        </li>
                      ))}
                    </ul>
                  ))}
              </Section>
            ) : null}
            {tidy.untaggedTotal > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.untagged' }, { count: tidy.untaggedTotal })}
                action={tidy.untagged.filter(offered).length > 1 ? (
                    <Button variant="onPane" onPress={() => void take(tidy.untagged.filter(offered))}>
                      {intl.formatMessage({ id: 'music.tidy.takeAll' }, { count: tidy.untagged.filter(offered).length })}
                    </Button>
                  ) : null}
                left={tidy.untaggedTotal - tidy.untagged.length}
              >
                {rows(tidy.untagged, 'correct')}
              </Section>
            ) : null}
            {tidy.unplayableTotal > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.unplayable' }, { count: tidy.unplayableTotal })}
                left={tidy.unplayableTotal - tidy.unplayable.length}
              >
                {rows(tidy.unplayable, 'delete')}
              </Section>
            ) : null}
            {tidy.gapsTotal > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.gaps' }, { count: tidy.gapsTotal })}
                note={intl.formatMessage({ id: 'music.tidy.gapsNote' })}
                left={tidy.gapsTotal - tidy.gaps.length}
              >
                <ul className={styles.tidyRows}>
                  {tidy.gaps.map(({ album, discs }) => (
                    <AlbumRow key={album.id} album={album} line={discs.map((disc) => gapLine(intl, disc)).join(' · ')} />
                  ))}
                </ul>
              </Section>
            ) : null}
            {tidy.missingTotal > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.missing' }, { count: tidy.missingTotal })}
                action={<Button variant="onPane" onPress={() => setForgetting(tidy.missingTotal)}>{intl.formatMessage({ id: 'music.tidy.forget' })}</Button>}
                note={intl.formatMessage({ id: 'music.tidy.missingNote' })}
                left={tidy.missingTotal - tidy.missing.length}
              >
                {rows(tidy.missing, 'none')}
              </Section>
            ) : null}
            {tidy.copiesTotal > 0 && !settled.has(HIDDEN) ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.copies' }, { count: tidy.copiesTotal })}
                action={<Button variant="onPane" onPress={() => void showCopies()}>{intl.formatMessage({ id: 'music.tidy.showCopies' })}</Button>}
                note={intl.formatMessage({ id: 'music.tidy.copiesNote' })}
                left={tidy.copiesTotal - tidy.copies.length}
              >
                {rows(tidy.copies, 'delete')}
              </Section>
            ) : null}
            {tidy.coverlessTotal > 0 ? (
              <Section
                title={intl.formatMessage({ id: 'music.tidy.coverless' }, { count: tidy.coverlessTotal })}
                left={tidy.coverlessTotal - tidy.coverless.length}
              >
                <ul className={styles.tidyRows}>
                  {tidy.coverless.map((album) => (
                    <AlbumRow key={album.id} album={album}>
                      {album.folderId !== undefined && canWrite(album.libraryId) && !given.has(album.id) ? (
                        <FileTrigger acceptedFileTypes={['image/*']} onSelect={(files) => files?.[0] && void giveCover(album, files[0])}>
                          <Button variant="onPane" aria-label={intl.formatMessage({ id: 'music.tidy.coverOf' }, { name: album.title })}>
                            {intl.formatMessage({ id: 'music.tidy.cover' })}
                          </Button>
                        </FileTrigger>
                      ) : null}
                    </AlbumRow>
                  ))}
                </ul>
              </Section>
            ) : null}
          </>
        )}
      </LoadedMusic>
      {forgetting !== null ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'music.tidy.forgetTitle' }, { count: forgetting })}
          description={intl.formatMessage({ id: 'music.tidy.forgetBody' })}
          confirmLabel={intl.formatMessage({ id: 'music.tidy.forget' })}
          isConfirming={isBusy}
          error={error ? { message: apiErrorTexts(intl, error).message } : null}
          onCancel={() => {
            setForgetting(null);
            setError(null);
          }}
          onConfirm={forget}
        />
      ) : null}
      {deleting ? (
        <DeleteEntryDialog
          libraryId={deleting.libraryId}
          entry={{ itemId: deleting.itemId, name: deleting.title, type: 'file' }}
          description={intl.formatMessage({ id: 'music.tidy.deleteBody' }, { path: where(deleting) })}
          onClose={() => setDeleting(null)}
          onReload={changed}
          onDeleted={() => {
            setDeleting(null);
            addToast({ variant: 'success', title: intl.formatMessage({ id: 'libraries.files.deleted' }, { name: deleting.title }) });
            changed();
          }}
        />
      ) : null}
    </>
  );
}
