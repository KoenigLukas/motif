import { useCallback, useState } from 'react';
import { useIntl } from 'react-intl';
import { useSession } from '../../session/SessionContext';
import type { LibrarySort } from '../../api';
import { CoverImage, EntityIcon, type PlaybackSourceKind } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { LibraryBrowserPane, useUsableLibraries, type PaneInitialFolder } from '../libraries';
import {
  choiceDetail,
  fileGoneAlert,
  itemUnsupportedAlert,
  libraryUnavailableAlert,
  noFilesRight,
  noFilesRightInfo,
  noSongsAlert,
} from './playFilesText';
import type { StartAlert } from './playText';
import {
  forgetPlay,
  readPlayMemory,
  rememberPlay,
  type PlayChoice,
  type PlayMemoryEntry,
  type PlayMemoryFileEntry,
  type PlayMemoryTarget,
} from './playMemory';
import styles from './PlayFiles.module.css';

export type { PlayChoice } from './playMemory';

export interface PlayFiles {
  /** The Files option is present and usable (BL-1). */
  readonly offered: boolean;
  /** The first read failed: Files is shown disabled with Retry. */
  readonly failed: boolean;
  /** True once `listLibraries` has answered or failed: the default source is final (FEAT-084.4). */
  readonly settled: boolean;
  /** The first read runs and Files is what would be shown: neither source is in effect yet. */
  readonly isPending: boolean;
  /** Where and in which sort the covers open: the remembered place, then the last one (BL-9). */
  readonly initialFolder: PaneInitialFolder | undefined;
  readonly initialSort: LibrarySort;
  readonly onPlaceChange: (place: PaneInitialFolder | null, sort: LibrarySort) => void;
  /** Changes when a refusal sends the covers back to the start. */
  readonly paneKey: number;
  /** Remembers the source of a successful start for this user and target (FR-PLAY-009, ADR 0090). */
  readonly remember: () => void;
  /** The source in effect: `files` only while Files is offered. */
  readonly source: PlaybackSourceKind;
  readonly setSource: (source: PlaybackSourceKind) => void;
  readonly choice: PlayChoice | null;
  /** An info alert for a right found lost by a re-read or by the pane (E3). */
  readonly note: StartAlert | null;
  readonly retry: () => void;
  readonly choose: (choice: PlayChoice | null) => void;
  readonly onRightsLost: () => void;
  /** The entries the server refused (BL-12). */
  readonly markedUnsupported: readonly { readonly libraryId: string; readonly itemId: string }[];
  /** The covers went because the right was lost: the checked source radio takes focus (BL-15). */
  readonly focusSource: boolean;
  readonly clearFocusSource: () => void;
  readonly onLibraryLost: (libraryId: string) => void;
  /** A library was published in the covers: its songs can be chosen from now on (BL-4a). */
  readonly onPublished: () => Promise<unknown>;
  /** The request source for `startPlayback`; null for Files without a choice. */
  readonly startSource: (shuffle?: boolean) =>
    | { readonly kind: 'bluetooth' }
    | {
        readonly kind: 'file';
        readonly libraryId: string;
        /** Absent: the library root, the whole library (D-207, D-224). */
        readonly itemId?: string;
        readonly sort?: 'name' | 'newest';
        readonly shuffle?: true;
        /** A song only: the songs after it follow. */
        readonly continueFolder?: true;
      }
    | null;
  /** BL-12: the alert of a refused file start the Files source owns, or null for the generic path. */
  readonly refused: (error: NormalizedApiError) => StartAlert | null;
  /** E10: a 404 for a file start whose target can still be read. */
  readonly fileGone: () => StartAlert;
}

/** Where the covers open for a remembered choice: a folder is seen from outside, chosen among the others. */
function placeOf(memory: PlayMemoryFileEntry | null): PaneInitialFolder | null {
  if (!memory) return null;
  const { choice } = memory;
  const path = choice.kind === 'folder' ? choice.folderPath.slice(0, -1) : choice.folderPath;
  return path.length > 0 ? { libraryId: choice.libraryId, path } : memory.folder;
}

/**
 * State of the Files source of the play sheet (browse-library BL-1, BL-2, BL-9, BL-12, BL-15):
 * the offer from `listLibraries`, the choice, and where the covers stand. Nothing is sent from here.
 */
export function usePlayFiles(target: PlayMemoryTarget): PlayFiles {
  const intl = useIntl();
  const { refreshMe, me } = useSession();
  const userId = me?.id ?? null;
  const libs = useUsableLibraries();
  // FEAT-084.4 (D-219): what this user last started here, read once when the sheet opens.
  const [memory] = useState<PlayMemoryEntry | null>(() =>
    userId ? readPlayMemory(userId, target) : null,
  );
  const memoryFile = memory?.source === 'file' ? memory : null;
  // The user's own pick always wins; until then the default is the remembered source, else Files.
  const [picked, setPicked] = useState<PlaybackSourceKind | null>(null);
  const wanted: PlaybackSourceKind = picked ?? (memory?.source === 'bluetooth' ? 'bluetooth' : 'files');
  const [sawOffered, setSawOffered] = useState(false);
  const [choice, setChoice] = useState<PlayChoice | null>(memoryFile?.choice ?? null);
  const [sort, setSort] = useState<LibrarySort>(memoryFile?.sort ?? 'default');
  const [paneKey, setPaneKey] = useState(0);
  const [removed, setRemoved] = useState(false);
  const [note, setNote] = useState<StartAlert | null>(null);
  const [place, setPlace] = useState<PaneInitialFolder | null>(() => placeOf(memoryFile));
  const [marks, setMarks] = useState<readonly { libraryId: string; itemId: string }[]>([]);
  const [focusSource, setFocusSource] = useState(false);

  const offered = !removed && libs.status === 'offered';
  const failed = !removed && libs.status === 'failed';
  const lost = removed || libs.status === 'not-offered';
  if (offered && !sawOffered) {
    setSawOffered(true);
    // Nothing to play yet, only libraries to publish: Files is offered, but not the default (BL-1).
    if (libs.usable.length === 0 && picked === null) {
      setPicked('bluetooth');
    }
  }

  // The right or the last usable library is gone while Files was selected: Bluetooth (BL-15, E3, E9).
  // A default Files that was never shown is not "lost".
  if (lost && wanted === 'files' && (picked === 'files' || sawOffered)) {
    setPicked('bluetooth');
    setChoice(null);
    setPlace(null);
    if (sawOffered) {
      setFocusSource(true);
    }
    if (libs.forbidden) {
      setNote(noFilesRightInfo(intl));
    }
  }
  // A chosen item whose library is no longer usable is cleared (BL-15).
  if (choice && offered && !libs.usable.some((library) => library.id === choice.libraryId)) {
    setChoice(null);
    setPlace(null);
  }

  /** The place is gone: the covers open anew at the libraries. */
  const startOver = () => {
    setPlace(null);
    setPaneKey((key) => key + 1);
  };

  const loseRight = useCallback(() => {
    setRemoved(true);
    setPicked('bluetooth');
    setChoice(null);
    setPlace(null);
    setNote(noFilesRightInfo(intl));
    void refreshMe();
    void libs.refresh();
  }, [refreshMe, libs, intl]);

  const isPending = libs.status === 'loading' && !removed && wanted === 'files';
  const source: PlaybackSourceKind = wanted === 'files' && (offered || isPending) ? 'files' : 'bluetooth';

  /** A refusal of the remembered choice: the memory of it goes (FR-PLAY-009). */
  const forgetRefused = () => {
    if (
      userId &&
      memoryFile &&
      choice &&
      memoryFile.choice.libraryId === choice.libraryId &&
      memoryFile.choice.itemId === choice.itemId
    ) {
      forgetPlay(userId, target);
    }
  };

  return {
    offered,
    failed,
    settled: libs.status !== 'loading',
    isPending,
    initialFolder: place ?? undefined,
    initialSort: sort,
    onPlaceChange: (next, nextSort) => {
      setPlace(next);
      setSort(nextSort);
    },
    paneKey,
    remember: () => {
      if (!userId) return;
      const savedAt = new Date().toISOString();
      if (source === 'files' && choice) {
        rememberPlay(userId, target, {
          source: 'file',
          choice,
          folder: { libraryId: choice.libraryId, path: choice.folderPath },
          sort: choice.sort,
          name: choice.name,
          savedAt,
        });
      } else if (source === 'bluetooth') {
        rememberPlay(userId, target, {
          source: 'bluetooth',
          name: intl.formatMessage({ id: 'playback.source.bluetooth' }),
          savedAt,
        });
      }
    },
    source,
    setSource: setPicked,
    choice,
    note,
    retry: libs.retry,
    markedUnsupported: marks,
    choose: setChoice,
    onRightsLost: () => {
      setFocusSource(true);
      loseRight();
    },
    focusSource,
    clearFocusSource: () => setFocusSource(false),
    onLibraryLost: (libraryId) => {
      setChoice((current) => (current?.libraryId === libraryId ? null : current));
      setPlace((current) => (current?.libraryId === libraryId ? null : current));
    },
    onPublished: libs.refresh,
    startSource: (shuffle?: boolean) => {
      if (source !== 'files') {
        return { kind: 'bluetooth' };
      }
      if (!choice) {
        return null;
      }
      // BL-9a: a folder start carries the sort the files were shown in (absent means Default); with
      // Shuffle it is the original order Shuffle off returns to (FEAT-028). A single file continues with
      // the files after it in that order (`continueFolder`, D-264).
      // BL-8 (D-207): a whole library is a folder start without `itemId`.
      const many = choice.kind !== 'file';
      const sort = choice.sort !== 'default' ? { sort: choice.sort } : {};
      const item = choice.itemId === undefined ? {} : { itemId: choice.itemId };
      if (many && shuffle) {
        return { kind: 'file', libraryId: choice.libraryId, ...item, ...sort, shuffle: true };
      }
      return { kind: 'file', libraryId: choice.libraryId, ...item, ...sort, ...(many ? {} : { continueFolder: true as const }) };
    },
    refused: (error) => {
      if (error.code && ['item_unsupported', 'library_unavailable', 'forbidden'].includes(error.code)) {
        forgetRefused();
      }
      switch (error.code) {
        case 'item_unsupported':
          // BL-12: the entry is shown as "Not supported" from now on.
          if (choice?.kind === 'file') {
            const refused = { libraryId: choice.libraryId, itemId: choice.itemId };
            setMarks((current) => [...current, refused]);
          }
          setChoice(null);
          // A folder or library is refused so only without a song in it or below it (D-251).
          return choice && choice.kind !== 'file' ? noSongsAlert(intl, choice.name) : itemUnsupportedAlert(intl);
        case 'library_unavailable':
          setChoice(null);
          startOver();
          void libs.refresh();
          return libraryUnavailableAlert(intl);
        case 'forbidden':
          loseRight();
          setNote(null);
          return noFilesRight(intl);
        default:
          return null;
      }
    },
    fileGone: () => {
      forgetRefused();
      setChoice(null);
      startOver();
      return fileGoneAlert(intl);
    },
  };
}

/** What starts, beside the buttons that start it (BL-9): its cover, its name in full and where it is from. */
export function PlayFilesChoice({ choice }: { readonly choice: PlayChoice }) {
  const intl = useIntl();
  return (
    <div role="group" aria-label={intl.formatMessage({ id: 'playback.files.chosenLabel' })} className={styles.choice}>
      <CoverImage
        libraryId={choice.libraryId}
        itemId={choice.coverItemId}
        size={40}
        className={styles.cover}
        fallback={<EntityIcon kind={choice.kind} size="md" />}
      />
      <span className={styles.words}>
        <span className={styles.name}>{choice.name}</span>
        <span className={styles.detail}>{choiceDetail(intl, choice)}</span>
      </span>
    </div>
  );
}

/** The covers of the libraries, right in the sheet. */
export function PlayFilesPane({ files }: { readonly files: PlayFiles }) {
  return (
    <LibraryBrowserPane
      key={files.paneKey}
      mode="start"
      choice={files.choice}
      onChoose={files.choose}
      onPlaceChange={files.onPlaceChange}
      onRightsLost={files.onRightsLost}
      onLibraryLost={files.onLibraryLost}
      onPublished={files.onPublished}
      initialFolder={files.initialFolder}
      initialSort={files.initialSort}
      markedUnsupported={files.markedUnsupported}
    />
  );
}
