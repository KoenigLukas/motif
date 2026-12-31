import { joinClasses } from '../../components/classNames';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useLatest } from '../../hooks/useTimers';
import { useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { Heading } from 'react-aria-components';
import type { LibrarySort, Playlist } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Alert, Button, DialogSurface, IconButton, SkeletonList, Switch } from '../../components';
import { CloseIcon } from '../../icons';
import { filesText, limitedText, noSongsAlert } from './playFilesText';
import { originNameOf } from './originNames';
import overlay from '../../components/Overlay.module.css';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useLateNotice } from '../shared/useLateNotice';
import { isUsableLibrary, LibraryBrowserPane, useUsableLibraries, type LibraryChoice, type PaneInitialFolder } from '../libraries';
import { AddFilesAvailabilityContext } from './FileAppendAvailability';
import { appendToQueue } from './FileAppendQueue';
import { AppendPlaylist, type PlaylistChoice, PlaylistTiles } from './AppendPlaylist';
import { usePlaylists } from '../music/usePlaylists';
import styles from './FileAppend.module.css';
import {
  addedFileText,
  appendText,
  addedFolderText,
} from './fileAppendText';
import type { FileQueueSlotContext } from './PlaybackSessionSlots';
import { volumeText } from './volumeText';

interface AppendNotice {
  readonly title: string;
  readonly body?: string;
  /** Conflict: send the same append again. Other: a read of the queue, never a repeated write (E16). */
  readonly retry?: 'send' | 'read';
  /** E15: "Back to libraries" returns the pane to its library list. */
  readonly back?: boolean;
}

type AppendChoice = LibraryChoice | PlaylistChoice;

export interface FileAppendProps {
  readonly context: FileQueueSlotContext;
}

/**
 * "Add songs" (CD6 queue QU-11, E11 to E16): the button in the queue header and the dialog with the
 * library browser in `append` mode. Drawn only while a usable library exists (the button's presence
 * is the `library_browse` check). The dialog stays open at the same folder after an add and is
 * never closed by an event; a lost right replaces the browser with one message (E13).
 */
export function FileAppend({ context }: FileAppendProps) {
  const intl = useIntl();
  const T = appendText(intl);
  const { api, refreshMe } = useSession();
  const libs = useUsableLibraries();
  const latest = useLatest(context);
  const libsLatest = useLatest(libs);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const pendingRef = useRef(false);
  const lastChoice = useRef<AppendChoice | null>(null);

  /** Counts openings and closings: an answer that meets a different count is no longer the dialog's (D-2). */
  const generation = useRef(0);
  const prevStatus = useRef(libs.status);

  const [open, setOpen] = useState(false);
  /** E13: the dialog shows the lost-right text instead of the browser. */
  const [lost, setLost] = useState(false);
  /** Add songs stays away after a lost right until the libraries answer offered again (QU-14). */
  const [hidden, setHidden] = useState(false);
  const [pending, setPending] = useState(false);
  const [status, setStatus] = useState('');
  const [notice, setNotice] = useState<AppendNotice | null>(null);
  const [marked, setMarked] = useState<readonly { libraryId: string; itemId: string }[]>([]);
  const [initialFolder, setInitialFolder] = useState<PaneInitialFolder | undefined>(undefined);
  /** The open playlist, in place of the libraries, and the song picked in it. */
  const [playlist, setPlaylist] = useState<Playlist | null>(null);
  const [pickedSong, setPickedSong] = useState<string | null>(null);
  /** The pane is mounted again after an add: the selection clears, the folder stays (QU-11). */
  const [paneKey, setPaneKey] = useState(0);
  /** The sort chosen in the dialog, kept across the remount after an add; Default when the dialog closes (BL-6a). */
  const [sort, setSort] = useState<LibrarySort>('default');
  /** BL-9a: the Shuffle switch of the dialog; applies to a folder, kept across an add, off when the dialog closes. */
  const [shuffle, setShuffle] = useState(false);
  const shuffleRef = useLatest(shuffle);

  useEffect(() => {
    // The libraries answer offered again after not being offered: Add songs reappears.
    if (prevStatus.current !== 'offered' && libs.status === 'offered') {
      setHidden(false);
    }
    prevStatus.current = libs.status;
  }, [libs.status]);

  const offered = libs.status === 'offered' && !hidden;
  const reportShown = useContext(AddFilesAvailabilityContext);
  useEffect(() => {
    reportShown(offered);
    return () => reportShown(false);
  }, [offered, reportShown]);

  const openDialog = () => {
    generation.current += 1;
    setOpen(true);
  };

  const { focusSoon } = useFocusHelpers();
  const close = () => {
    generation.current += 1;
    setOpen(false);
    setLost(false);
    setNotice(null);
    setStatus('');
    setMarked([]);
    setInitialFolder(undefined);
    setPlaylist(null);
    setPickedSong(null);
    setSort('default');
    setShuffle(false);
    focusSoon(() => buttonRef.current);
  };

  const backToLibraries = () => {
    setNotice(null);
    setStatus('');
    setInitialFolder(undefined);
    setPlaylist(null);
    setPickedSong(null);
    setPaneKey((key) => key + 1);
  };

  const late = useLateNotice();
  /**
   * What came of an append, in the dialog. Once the dialog is closed or the user has turned to another
   * playback, a failure is a toast that names the place and what was not added.
   */
  const say = (next: AppendNotice, choice: AppendChoice, current: () => boolean, isUnclear = false) => {
    if (current()) {
      setNotice(next);
      return;
    }
    const { session } = latest.current;
    const title = intl.formatMessage({ id: isUnclear ? 'libraryPlay.addUnclear' : 'libraryPlay.notAdded' }, { name: choice.name });
    // `report` names the place itself once the page of the playback is gone.
    late.report(session, { variant: 'danger', title, ...(isUnclear ? {} : { body: next.title }) }, (toast) =>
      late.tell({ ...toast, title: `${originNameOf(intl, session)}: ${title}` }),
    );
  };

  const rightsLost = () => {
    // E13: the browser goes, rights, libraries and the session are re-read, no success is claimed.
    setLost(true);
    setHidden(true);
    void refreshMe();
    // Add songs comes back only if the re-read still shows a usable library (QU-14).
    void libsLatest.current.refresh().then((list) => {
      if (list?.some(isUsableLibrary)) {
        setHidden(false);
      }
    });
    latest.current.refresh();
  };

  const fail = async (error: NormalizedApiError, choice: AppendChoice, current: () => boolean) => {
    const ctx = latest.current;
    switch (error.code) {
      case 'forbidden':
        if (current()) {
          rightsLost();
        } else {
          void refreshMe();
          void libsLatest.current.refresh();
          ctx.refresh();
          say({ title: T.APPEND_FORBIDDEN_TEXT }, choice, current);
        }
        return;
      case 'item_unsupported':
        if (current() && choice.kind === 'file' && !('music' in choice)) {
          setMarked((list) => [...list, { libraryId: choice.libraryId, itemId: choice.itemId }]);
        }
        // A folder is refused so only without a song in it or below it (D-251).
        say(
          choice.kind === 'file' ? { title: T.UNSUPPORTED_TEXT, body: T.UNSUPPORTED_BODY } : { title: noSongsAlert(intl, choice.name).title },
          choice,
          current,
        );
        return;
      case 'not_found': {
        // E15: the session is re-read first; the text shows only while the session is still readable.
        const read = await ctx.rereadQueue();
        void libsLatest.current.refresh();
        if (read.gone) {
          return;
        }
        say(
          read.session === null
            ? { title: apiErrorTexts(intl, error).message, body: apiErrorTexts(intl, error).recovery ?? undefined, retry: 'read' }
            : { title: T.GONE_TEXT, body: T.GONE_BODY, back: true },
          choice,
          current,
        );
        return;
      }
      case 'library_unavailable':
        void libsLatest.current.refresh();
        say({ title: T.UNAVAILABLE_TEXT, body: T.UNAVAILABLE_BODY, back: true }, choice, current);
        return;
      case 'session_not_active':
        ctx.refresh();
        // With the dialog closed the end of the playback is told on its own.
        if (current()) {
          setNotice({ title: volumeText(intl).ENDED_TEXT });
        }
        return;
      default:
        // E16: the queue is re-read first, so Try again is a read.
        await ctx.rereadQueue();
        say(
          { title: apiErrorTexts(intl, error).message, body: apiErrorTexts(intl, error).recovery ?? undefined, retry: 'read' },
          choice,
          current,
          error.kind === 'network' || error.status >= 500,
        );
    }
  };

  /** QU-11, QU-12: one append; a stale conflict is re-read and retried once, silently. */
  const send = async (choice: AppendChoice) => {
    if (!api || pendingRef.current) {
      return;
    }
    const gen = generation.current;
    /** False once the dialog was closed (or opened again) or its playback was left: the answer then updates only the queue. */
    const current = () => gen === generation.current && late.isHere();
    pendingRef.current = true;
    lastChoice.current = choice;
    setPending(true);
    setNotice(null);
    setStatus(T.ADDING_TEXT);
    try {
      const item = 'music' in choice ? choice.music : { ...choice, shuffle: shuffleRef.current };
      const result = await latest.current.takeTurn(() =>
        appendToQueue({
          api,
          item,
          queue: latest.current.queue,
          session: () => latest.current.session,
          reread: () => latest.current.rereadQueue(),
        }),
      );
      switch (result.kind) {
        case 'added':
          latest.current.setQueue(result.queue);
          if (current()) {
            const added = choice.kind === 'file' ? addedFileText(intl, choice.name) : addedFolderText(intl, result.added, result.skipped);
            setStatus(result.queue.limited ? `${added} ${limitedText(intl)}` : added);
            if ('music' in choice) {
              setPickedSong(null);
            } else {
              setInitialFolder({ libraryId: choice.libraryId, path: choice.folderPath });
              setSort(choice.sort);
              setPaneKey((key) => key + 1);
            }
          } else if (result.queue.limited) {
            // Nothing else says that files were left out once the dialog is not this addition's any more.
            late.tell({ variant: 'info', title: `${originNameOf(intl, latest.current.session)}: ${limitedText(intl)}` });
          }
          return;
        case 'failed':
          await fail(result.error, choice, current);
          return;
        case 'gone':
          return;
        case 'conflict':
          say({ title: T.APPEND_CONFLICT_TEXT, body: T.APPEND_CONFLICT_BODY, retry: 'send' }, choice, current);
      }
    } finally {
      pendingRef.current = false;
      setPending(false);
      if (current()) {
        // An answer that set no status of its own (a refusal) clears "Adding...".
        setStatus((text) => (text === T.ADDING_TEXT ? '' : text));
      }
    }
  };

  const retry = () => {
    const action = notice?.retry;
    if (action === 'send' && lastChoice.current) {
      void send(lastChoice.current);
    } else if (action === 'read') {
      void latest.current.rereadQueue().then(() => setNotice(null));
    }
  };

  /** D-7: a changed selection or folder makes "Try again" on a conflict stale: it would add what is no longer chosen. */
  const selectionChanged = (itemId: string | null) => {
    if (notice?.retry === 'send' && itemId !== lastChoice.current?.itemId) {
      setNotice(null);
    }
  };

  return (
    <>
      {offered ? (
        <Button ref={buttonRef} variant="secondary" aria-label={T.ADD_FILES_LABEL} onPress={openDialog}>
          {T.ADD_FILES_BUTTON}
        </Button>
      ) : null}
      {open ? (
        <DialogSurface
          isOpen
          isDismissable
          variant="sheet"
          onOpenChange={(next) => {
            if (!next) {
              close();
            }
          }}
          surfaceClassName={lost ? '' : (styles.tall ?? '')}
          className={styles.dialog ?? ''}
        >
          <div className={styles.head}>
            <Heading slot="title" level={2} className={joinClasses(overlay.title, styles.title)}>
              {intl.formatMessage({ id: 'playback.append.title' }, { place: context.session.originName })}
            </Heading>
            <IconButton aria-label={T.APPEND_CLOSE_LABEL} variant="quiet" onPress={close}>
              <CloseIcon size="sm" />
            </IconButton>
          </div>
          {lost ? (
            <Alert variant="danger" title={T.APPEND_FORBIDDEN_TEXT} />
          ) : (
            <>
              {notice ? (
                <Alert
                  variant={notice.retry === 'send' ? 'warning' : 'danger'}
                  title={notice.title}
                  body={notice.body}
                  action={
                    notice.retry
                      ? { label: T.TRY_AGAIN, onPress: retry }
                      : notice.back
                        ? { label: T.BACK_TO_LIBRARIES, onPress: backToLibraries }
                        : undefined
                  }
                  onDismiss={notice.retry || notice.back ? undefined : () => setNotice(null)}
                />
              ) : null}
              {playlist ? (
                <AppendPlaylist
                  key={playlist.id}
                  playlist={playlist}
                  picked={pickedSong}
                  isPending={pending}
                  statusMessage={status}
                  onPick={(id) => {
                    setPickedSong(id);
                    setStatus('');
                    selectionChanged(id);
                  }}
                  onAdd={(choice) => void send(choice)}
                  onBack={backToLibraries}
                  onDone={close}
                />
              ) : (
                <WithPlaylists>
                  {(playlists) => (
                    <LibraryBrowserPane
                      key={paneKey}
                      mode="append"
                      onChoose={(choice) => void send(choice)}
                      onRightsLost={rightsLost}
                      onDone={close}
                      isChoosePending={pending}
                      statusMessage={status}
                      initialFolder={initialFolder}
                      initialSort={sort}
                      markedUnsupported={marked}
                      onSelectionChange={selectionChanged}
                      folderOption={
                        <Switch label={filesText(intl).SHUFFLE_LABEL} isSelected={shuffle} isDisabled={pending} onChange={setShuffle} />
                      }
                      {...(playlists.length > 0
                        ? {
                            backLabel: intl.formatMessage({ id: 'playback.append.start' }),
                            above: (
                              <PlaylistTiles
                                playlists={playlists}
                                onOpen={(next) => {
                                  setNotice(null);
                                  setStatus('');
                                  setPlaylist(next);
                                }}
                              />
                            ),
                          }
                        : {})}
                    />
                  )}
                </WithPlaylists>
              )}
            </>
          )}
        </DialogSurface>
      ) : null}
    </>
  );
}

/** Asks for the playlists while the dialog is open. Without an answer the folders are there alone. */
function WithPlaylists({ children }: { readonly children: (playlists: readonly Playlist[]) => ReactNode }) {
  const intl = useIntl();
  const { state } = usePlaylists();
  if (state.status === 'loading') return <SkeletonList rows={3} statusText={intl.formatMessage({ id: 'music.loading' })} />;
  return children(state.status === 'ready' ? state.data.items.filter(({ songs }) => songs > 0) : []);
}
