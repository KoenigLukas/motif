import { useId, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Library, type MotifApiClient, type PlaybackSession } from '../../../api';
import type { components } from '../../../api/generated/app-api';
import { type PlayAction } from '../../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../../errors';
import { useLatest } from '../../../hooks/useTimers';
import { useSession } from '../../../session/SessionContext';
import { useRetryCountdown } from '../../account/useRetryCountdown';
import { appendText } from '../../playback/fileAppendText';
import { appendToQueue } from '../../playback/FileAppendQueue';
import type { QueueReread } from '../../playback/PlaybackSessionSlots';
import { fileGoneAlert, itemUnsupportedAlert, libraryUnavailableAlert, limitedText } from '../../playback/playFilesText';
import { rememberPlay, type PlayChoice } from '../../playback/playMemory';
import { startErrorAlert } from '../../playback/playText';
import { joinNames } from '../../shared/format';
import { useLateNotice } from '../../shared/useLateNotice';
import { LibraryPlayDialog, type LibraryPlayView } from './LibraryPlayDialog';
import { canPlayFrom, playKey, readItem, type PlayItem } from './libraryItem';
import { hasQueue, placeOffer, type PlaceOffer } from './placeOffer';
import { isSamePlace, placeNames, readPlaces, type Place, type PlacesRead } from './readPlaces';
import type { Places } from './usePlaces';

/** Between two looks for an unanswered start, as in the play sheet (E13). */
const CHECK_AGAIN_MS = 3000;

/** The answers to a start that say for certain that nothing plays. */
const REFUSED_BY_NODE: readonly string[] = ['node_refused', 'node_timeout', 'audio_engine_unavailable'];
/** Refusals another try cannot change. */
const FINAL: readonly string[] = ['not_found', 'forbidden', 'item_unsupported', 'source_unsupported', 'group_empty'];

/** The request may have been carried out all the same. */
const isUnclear = (error: NormalizedApiError) =>
  error.kind === 'network' || (error.status >= 500 && !REFUSED_BY_NODE.includes(error.code ?? ''));

export interface LibraryPlayOptions {
  readonly places: Places;
  /** The library on screen; null while it loads. `music`: a view over all of them. */
  readonly library: Library | 'music' | null;
  /** The new playback, once it is in the session list. The user stays where they are (D-244). */
  readonly onStarted?: (sessionId: string) => void;
}

export interface LibraryPlay {
  /** What a start means now; null: no Play at all (no place to use, or a library that is off). */
  readonly offer: PlaceOffer | null;
  /** Why nothing can start in the chosen place; show it once, under `reasonId` (`PlaceChips` does). */
  readonly reason: string | null;
  readonly reasonId: string;
  /** The Play control of an item for `CoverTile`, `SongRow` or a button; undefined: none. */
  readonly playAction: (item: PlayItem) => PlayAction | undefined;
  /** Adds an item to the queue of the chosen place; undefined where no queue takes it. */
  readonly appendAction: (item: PlayItem) => PlayAction | undefined;
  /** Puts the songs of a music view right after the current one; undefined as for `appendAction`. */
  readonly nextAction: (item: PlayItem) => PlayAction | undefined;
  /** The question and every message. Render it once. */
  readonly dialog: ReactNode;
}

/** A whole library goes into no queue. */
const canAppend = (item: PlayItem) => item.kind === 'music' || item.itemId !== undefined;

function startSource(item: PlayItem): components['schemas']['StartPlaybackRequest']['source'] {
  if (item.kind === 'music') {
    return {
      kind: 'music',
      selection: item.selection,
      ...(item.startAt ? { startAt: item.startAt } : {}),
      ...(item.shuffle ? { shuffle: true } : {}),
    };
  }
  return {
    kind: 'file',
    libraryId: item.libraryId,
    ...(item.itemId === undefined ? {} : { itemId: item.itemId }),
    ...(item.sort !== 'default' ? { sort: item.sort } : {}),
    // The songs after a pressed one follow (D-264).
    ...(item.kind === 'file' ? { continueFolder: true } : {}),
  };
}

/** One "Play now" from its first press to its end. */
interface Attempt {
  readonly item: PlayItem;
  readonly place: Place;
  /** The playbacks the user agreed to end. */
  readonly agreed: ReadonlySet<string>;
  /** Where the music has ended for it so far. */
  readonly ended: readonly string[];
}

interface Now extends PlacesRead {
  readonly place: Place;
  readonly offer: PlaceOffer;
  readonly sessions: readonly PlaybackSession[];
}

interface Busy {
  readonly key: string;
  readonly verb: 'play' | 'append' | 'next';
}

async function readQueue(api: MotifApiClient, sessionId: string): Promise<QueueReread & { readonly error?: NormalizedApiError }> {
  const params = { path: { sessionId } };
  const [session, queue] = await Promise.all([
    callApi(() => api.client.GET('/playback/sessions/{sessionId}', { params })),
    callApi(() => api.client.GET('/playback/sessions/{sessionId}/queue', { params })),
  ]);
  const failed = !session.ok ? session.error : !queue.ok ? queue.error : undefined;
  return {
    session: session.ok ? session.data : null,
    queue: queue.ok ? queue.data : null,
    gone: failed?.status === 404,
    ...(failed ? { error: failed } : {}),
  };
}

/**
 * Starting music from the Library in the chosen place (D-244, FR-APP-017): at once where it is quiet; where
 * music plays only after the answer to one question, which names all that ends. Nothing is stopped
 * before the item and the place were read again, and no start is sent twice without a look at the playbacks.
 */
export function useLibraryPlay({ places, library, onStarted }: LibraryPlayOptions): LibraryPlay {
  const intl = useIntl();
  const { api, me, sessions, refreshMe, refreshSessions } = useSession();
  const late = useLateNotice();
  const reasonId = useId();
  const [view, setView] = useState<LibraryPlayView | null>(null);
  const [busy, setBusy] = useState<Busy | null>(null);
  const busyRef = useRef(false);
  /** The message about an unanswered start was closed: what comes of it is a toast. */
  const dismissed = useRef(false);
  const [isDismissed, setIsDismissed] = useState(false);
  const dismiss = (value: boolean) => {
    dismissed.current = value;
    setIsDismissed(value);
  };
  const [isChecking, setIsChecking] = useState(false);
  const engineWait = useRetryCountdown();
  const latest = useLatest({ onStarted, refreshPlaces: places.refresh });

  const place = places.chosen;
  const offer = place !== null && library !== null && (library === 'music' || canPlayFrom(library)) ? placeOffer(intl, place, sessions) : null;
  const text = {
    ended: (names: readonly string[]) => intl.formatMessage({ id: 'libraryPlay.ended' }, { places: joinNames(intl, names) }),
    notStarted: (name: string) => intl.formatMessage({ id: 'libraryPlay.notStarted' }, { name }),
  };

  /** Runs one press at a time; a second one waits for the first to end. */
  async function run(item: PlayItem, verb: Busy['verb'], work: (api: MotifApiClient) => Promise<void>): Promise<void> {
    if (!api || busyRef.current) return;
    busyRef.current = true;
    dismiss(false);
    setBusy({ key: playKey(item), verb });
    engineWait.clear();
    try {
      await work(api);
    } finally {
      busyRef.current = false;
      setBusy(null);
      setIsChecking(false);
    }
  }

  function show(message: Omit<Extract<LibraryPlayView, { kind: 'message' }>, 'kind'>): void {
    if (late.isHere() && !dismissed.current) {
      setView({ kind: 'message', ...message });
    } else {
      setView(null);
      late.tell({ variant: 'danger', title: message.title, ...(message.body ? { body: message.body } : {}) });
    }
  }

  /** A message about a start that did not happen; what has ended for it is said first. */
  function showNotStarted(attempt: Attempt, reason: string | undefined, retry?: () => void): void {
    const { ended, item } = attempt;
    show({
      title: ended.length > 0 ? intl.formatMessage({ id: 'libraryPlay.endedNotStarted' }, { places: joinNames(intl, ended), name: item.name }) : text.notStarted(item.name),
      body: reason,
      action: retry ? { label: intl.formatMessage({ id: 'libraryPlay.tryAgain' }), onPress: retry } : undefined,
    });
  }

  /** The message of a failure that belongs to the item, not to the place; null: another failure. */
  function itemReason(error: NormalizedApiError): string | null {
    const alert =
      error.code === 'item_unsupported' ? itemUnsupportedAlert(intl) : error.code === 'library_unavailable' ? libraryUnavailableAlert(intl) : null;
    return alert && [alert.title, alert.body].filter(Boolean).join(' ');
  }

  function showNoSongs(item: PlayItem, ended: readonly string[] = []): void {
    show({
      title: intl.formatMessage({ id: 'libraryPlay.noSongs' }, { name: item.name }),
      body: ended.length > 0 ? text.ended(ended) : undefined,
    });
  }

  /** The place and all playbacks as they are now; a string says why they are not known. */
  async function readNow(client: MotifApiClient, wanted: Place): Promise<Now | NormalizedApiError | 'gone'> {
    const [read, list] = await Promise.all([readPlaces(client), callApi(() => client.client.GET('/playback/sessions'))]);
    if (!read.ok) return read.error;
    if (!list.ok) return list.error;
    const found = read.data.places.find((candidate) => isSamePlace(candidate, wanted));
    return found
      ? { ...read.data, place: found, sessions: list.data.items, offer: placeOffer(intl, found, list.data.items) }
      : 'gone';
  }

  /** Step 1: everything is read again; then the music starts, the question is asked, or a message says why not. */
  async function playNow(client: MotifApiClient, attempt: Attempt): Promise<void> {
    const again = () => void run(attempt.item, 'play', (next) => playNow(next, attempt));
    const [now, check] = await Promise.all([readNow(client, attempt.place), readItem(client, attempt.item)]);
    if (!check.ok) {
      const { error } = check;
      const reason = error.code === 'not_found' ? fileGoneAlert(intl).title : (itemReason(error) ?? apiErrorTexts(intl, error).message);
      showNotStarted(attempt, reason, error.code === 'not_found' || error.code === 'forbidden' ? undefined : again);
      return;
    }
    if (check.data.kind === 'no_songs') {
      showNoSongs(attempt.item, attempt.ended);
      return;
    }
    if (check.data.kind !== 'ready') {
      showNotStarted(attempt, check.data.kind === 'gone' ? fileGoneAlert(intl).title : itemUnsupportedAlert(intl).title);
      return;
    }
    const { choice } = check.data;
    if (now === 'gone') {
      latest.current.refreshPlaces();
      showNotStarted(attempt, intl.formatMessage({ id: 'libraryPlay.placeGone' }, { place: attempt.place.name }));
      return;
    }
    if ('displayClass' in now) {
      showNotStarted(attempt, apiErrorTexts(intl, now).message, again);
      return;
    }

    const next: Attempt = { ...attempt, place: now.place };
    if (now.offer.kind === 'play') {
      await start(client, next, choice, now.sessions);
      return;
    }
    const { ending } = now.offer;
    const isAgreed = ending.length > 0 && ending.every(({ id }) => attempt.agreed.has(id));
    // A playback that refused to stop is stopping for good: the second try goes on with it.
    if (now.offer.kind === 'blocked' && !isAgreed) {
      latest.current.refreshPlaces();
      showNotStarted(attempt, now.offer.reason, again);
      return;
    }
    if (!isAgreed) {
      if (late.isHere()) {
        setView({
          kind: 'question',
          item: attempt.item,
          place: now.place,
          ending: ending.map((session) => ({ session, places: placeNames(session.members, now.roomNames) })),
          canAppend: now.offer.kind === 'ask' && now.offer.appendTo !== null && canAppend(attempt.item),
        });
      }
      return;
    }
    const ended = await stopAll(client, next, ending, now.roomNames);
    if (ended !== null) await start(client, { ...next, ended }, choice, now.sessions);
  }

  /** Steps 2 and 3: ends the agreed playbacks, one after the other. Null: a message says what did not end. */
  async function stopAll(
    client: MotifApiClient,
    attempt: Attempt,
    ending: readonly PlaybackSession[],
    roomNames: ReadonlyMap<string, string>,
  ): Promise<readonly string[] | null> {
    const ended = new Set(attempt.ended);
    const stopped = () => ({ ...attempt, ended: [...ended] });
    const again = () => void run(attempt.item, 'play', (next) => playNow(next, stopped()));
    for (const session of ending) {
      const result = await callApi(() =>
        client.client.POST('/playback/sessions/{sessionId}/stop', { params: { path: { sessionId: session.id } } }),
      );
      if (result.ok) {
        const ids = (wanted: string) => result.data.members.filter((member) => member.result === wanted).map((member) => member.speakerId);
        const refused = ids('refused');
        const nameOf = (id: string) =>
          session.members.find(({ speaker }) => speaker.id === id)?.speaker.name ?? intl.formatMessage({ id: 'shell.stop.otherSpeakers' }, { count: 1 });
        const still = placeNames(session.members.filter(({ speaker }) => refused.includes(speaker.id)), roomNames);
        for (const name of placeNames(session.members, roomNames)) if (!still.includes(name)) ended.add(name);
        if (refused.length > 0) {
          void refreshSessions();
          show({
            title: intl.formatMessage({ id: 'libraryPlay.stopRefused' }, { names: joinNames(intl, refused.map(nameOf)), count: refused.length, name: attempt.item.name }),
            body: ended.size > 0 ? text.ended([...ended]) : undefined,
            action: { label: intl.formatMessage({ id: 'libraryPlay.tryAgain' }), onPress: again },
          });
          return null;
        }
        const unconfirmed = ids('unconfirmed');
        if (unconfirmed.length > 0) {
          late.tell({
            variant: 'warning',
            persistent: true,
            title: intl.formatMessage({ id: 'shell.stop.unconfirmed' }, { names: joinNames(intl, unconfirmed.map(nameOf)), count: unconfirmed.length }),
          });
        }
        continue;
      }
      if (result.error.code === 'forbidden') {
        void refreshMe();
        showNotStarted(stopped(), apiErrorTexts(intl, result.error).message);
        return null;
      }
      // No answer, or a playback that is gone or changed: only a new read says whether its music has ended.
      const now = await readNow(client, attempt.place);
      const isKnown = now !== 'gone' && !('displayClass' in now);
      const names = placeNames(session.members, roomNames);
      if (!isKnown || now.sessions.some(({ id }) => id === session.id)) {
        void refreshSessions();
        show({
          title: intl.formatMessage({ id: isKnown ? 'libraryPlay.notStopped' : 'libraryPlay.stopUnclear' }, { places: joinNames(intl, names), name: attempt.item.name }),
          body: ended.size > 0 ? text.ended([...ended]) : undefined,
          action: { label: intl.formatMessage({ id: 'libraryPlay.tryAgain' }), onPress: again },
        });
        return null;
      }
      if (now.offer.kind === 'blocked') {
        // It left this user's list and its speakers are still held: nothing has ended for certain.
        latest.current.refreshPlaces();
        showNotStarted(stopped(), now.offer.reason, again);
        return null;
      }
      for (const name of names) ended.add(name);
    }
    return [...ended];
  }

  /** Step 4: the start alone. "Try again" repeats only this. */
  async function start(client: MotifApiClient, attempt: Attempt, choice: PlayChoice | null, before: readonly PlaybackSession[]): Promise<void> {
    const { item, place: target } = attempt;
    const again = () => void run(item, 'play', (next) => start(next, attempt, choice, before));
    const result = await callApi(() =>
      client.client.POST('/playback/sessions', {
        body: {
          target: { kind: target.kind, id: target.id },
          source: startSource(item),
        },
      }),
    );
    if (result.ok) {
      await started(attempt, choice, result.data.id, result.data.file?.limited);
      return;
    }
    const { error } = result;
    if (isUnclear(error)) {
      await lookForStart(client, attempt, choice, before, again);
      return;
    }
    void refreshSessions();
    latest.current.refreshPlaces();
    if (error.code === 'forbidden') void refreshMe();
    // A folder or library with no song in it or below it (D-251).
    if (error.code === 'item_unsupported' && item.kind !== 'file') {
      showNoSongs(item, attempt.ended);
      return;
    }
    let reason = itemReason(error);
    if (reason === null && error.code === 'not_found') {
      const now = await readNow(client, target);
      reason = now === 'gone' ? intl.formatMessage({ id: 'libraryPlay.placeGone' }, { place: target.name }) : fileGoneAlert(intl).title;
    }
    if (reason === null) {
      const alert = startErrorAlert(intl, error, {
        target,
        names: new Map(target.speakers.map(({ id, name }) => [id, name])),
        canManage: false,
      });
      if (alert.retryAfterSeconds !== undefined) engineWait.start(alert.retryAfterSeconds);
      reason = alert.title;
    }
    showNotStarted(attempt, reason, FINAL.includes(error.code ?? '') ? undefined : again);
  }

  /** Step 5 (E13): no second start before the server has said whether the first one went through. */
  async function lookForStart(
    client: MotifApiClient,
    attempt: Attempt,
    choice: PlayChoice | null,
    before: readonly PlaybackSession[],
    again: () => void,
  ): Promise<void> {
    const { item, place: target, ended } = attempt;
    setIsChecking(true);
    // Away from the page only the end of it is told.
    if (late.isHere()) {
      show({
        title: intl.formatMessage({ id: 'libraryPlay.startUnclear' }, { name: item.name, place: target.name }),
        body: ended.length > 0 ? text.ended(ended) : undefined,
        isWaiting: true,
      });
    }
    const known = new Set(before.map(({ id }) => id));
    for (;;) {
      const now = await readNow(client, target);
      if (!late.isSameUser()) return;
      if (now === 'gone') {
        showNotStarted(attempt, intl.formatMessage({ id: 'libraryPlay.placeGone' }, { place: target.name }));
        return;
      }
      if (!('displayClass' in now)) {
        const found = now.sessions.find(
          (session) =>
            !known.has(session.id) &&
            session.lifecycle !== 'ending' &&
            isSamePlace(session.origin, target) &&
            // A Spotify session has no `startedBy` either, and is never this start (FR-AUDIO-004).
            session.source.kind === 'file' &&
            (session.startedBy == null || session.startedBy.id === me?.id),
        );
        if (found) {
          await started(attempt, choice, found.id);
          return;
        }
        void refreshSessions();
        latest.current.refreshPlaces();
        const reason = now.offer.kind === 'blocked' ? now.offer.reason : now.offer.kind === 'ask' ? intl.formatMessage({ id: 'libraryPlay.takenMeanwhile' }, { place: target.name }) : undefined;
        showNotStarted(attempt, reason, again);
        return;
      }
      await new Promise<void>((resolve) => {
        window.setTimeout(resolve, CHECK_AGAIN_MS);
      });
      if (!late.isSameUser()) return;
    }
  }

  async function started({ item, place: target }: Attempt, choice: PlayChoice | null, sessionId: string, isLimited = false): Promise<void> {
    if (me && choice !== null && item.kind !== 'music') {
      rememberPlay(me.id, target, {
        source: 'file',
        choice,
        folder: { libraryId: item.libraryId, path: choice.folderPath },
        sort: item.sort,
        name: item.name,
        savedAt: new Date().toISOString(),
      });
    }
    await refreshSessions();
    latest.current.refreshPlaces();
    late.tell({
      variant: 'success',
      title: intl.formatMessage({ id: 'playback.start.playingIn' }, { source: item.name, target: target.name }),
      ...(isLimited ? { body: limitedText(intl) } : {}),
    });
    if (late.isHere()) {
      setView(null);
      latest.current.onStarted?.(sessionId);
    }
  }

  /** The music that was to take the item has ended: starting it is what is left to offer. */
  function showQueueEnded(item: PlayItem, target: Place): void {
    void refreshSessions();
    latest.current.refreshPlaces();
    show({
      title: intl.formatMessage({ id: 'libraryPlay.queueEnded' }, { place: target.name, name: item.name }),
      action: { label: intl.formatMessage({ id: 'libraryPlay.playNow' }), onPress: () => play(item, target) },
    });
  }

  async function append(client: MotifApiClient, item: PlayItem, target: Place, isNext = false): Promise<void> {
    if (item.kind === 'library') return;
    const added = item.kind === 'music' ? { kind: item.kind, selection: item.selection, next: isNext } : item.itemId === undefined ? null : { ...item, kind: item.kind, itemId: item.itemId };
    if (added === null) return;
    const again = () => void run(item, isNext ? 'next' : 'append', (client) => append(client, item, target, isNext));
    const notAdded = (reason: string | undefined, retry?: () => void) =>
      show({
        title: intl.formatMessage({ id: 'libraryPlay.notAdded' }, { name: item.name }),
        body: reason,
        action: retry ? { label: intl.formatMessage({ id: 'libraryPlay.tryAgain' }), onPress: retry } : undefined,
      });

    // The queue of the place as it is now, never the one of a playback that has taken over a part of it.
    const list = await callApi(() => client.client.GET('/playback/sessions'));
    if (!list.ok) {
      notAdded(apiErrorTexts(intl, list.error).message, again);
      return;
    }
    const session = list.data.items.find((each) => each.lifecycle === 'active' && isSamePlace(each.origin, target) && hasQueue(each));
    const first = session ? await readQueue(client, session.id) : null;
    if (!session || first === null || first.gone) {
      showQueueEnded(item, target);
      return;
    }
    if (first.queue === null) {
      notAdded(first.error && apiErrorTexts(intl, first.error).message, again);
      return;
    }
    let current = first.session ?? session;
    const result = await appendToQueue({
      api: client,
      item: added,
      queue: first.queue,
      session: () => current,
      reread: async () => {
        const read = await readQueue(client, session.id);
        current = read.session ?? current;
        return read;
      },
    });
    void refreshSessions();
    switch (result.kind) {
      case 'added':
        late.tell({
          variant: 'success',
          title: intl.formatMessage({ id: isNext ? 'libraryPlay.addedNext' : 'libraryPlay.added' }, { name: item.name, place: target.name, skipped: result.skipped }),
          ...(result.queue.limited ? { body: limitedText(intl) } : {}),
        });
        if (late.isHere()) setView(null);
        return;
      case 'gone':
        showQueueEnded(item, target);
        return;
      case 'conflict':
        notAdded(appendText(intl).APPEND_CONFLICT_TEXT, again);
        return;
      case 'failed': {
        const { error } = result;
        if (error.code === 'session_not_active') {
          showQueueEnded(item, target);
        } else if (error.code === 'item_unsupported' && item.kind !== 'file') {
          showNoSongs(item);
        } else if (isUnclear(error)) {
          show({ title: intl.formatMessage({ id: 'libraryPlay.addUnclear' }, { name: item.name }) });
        } else {
          if (error.code === 'forbidden') void refreshMe();
          const reason = error.code === 'not_found' ? fileGoneAlert(intl).title : (itemReason(error) ?? apiErrorTexts(intl, error).message);
          notAdded(reason, FINAL.includes(error.code ?? '') ? undefined : again);
        }
      }
    }
  }

  function play(item: PlayItem, target: Place, agreed: ReadonlySet<string> = new Set()): void {
    void run(item, 'play', (client) => playNow(client, { item, place: target, agreed, ended: [] }));
  }

  /** A press while an unanswered start is still looked for brings its message back. */
  function press(action: () => void): void {
    if (isChecking) dismiss(false);
    else action();
  }

  const isBlocked = offer?.kind === 'blocked';
  const reason = offer?.kind === 'blocked' ? offer.reason : null;
  const actionFor = (item: PlayItem, verb: Busy['verb'], label: string, onPress: () => void): PlayAction => {
    const isRunning = busy?.verb === verb && busy.key === playKey(item);
    return {
      label,
      onPress: () => press(onPress),
      // While an unanswered start is looked for, its own button brings the message back.
      isPending: isRunning && view === null && !isChecking,
      // One request at a time: the others wait, the running one is marked.
      isDisabled: isBlocked || (busy !== null && !isRunning),
      ...(isBlocked ? { describedBy: reasonId } : {}),
    };
  };

  return {
    offer,
    reason,
    reasonId,
    playAction: (item) =>
      offer === null || place === null
        ? undefined
        : actionFor(
            item,
            'play',
            // A song row shows its title and its artist: its name has both, in that order (WCAG 2.5.3).
            item.artist
              ? intl.formatMessage({ id: 'libraryPlay.playSong' }, { name: item.name, artist: item.artist, place: place.name })
              : intl.formatMessage({ id: 'libraryPlay.play' }, { name: item.name, place: place.name }),
            () => play(item, place),
          ),
    appendAction: (item) =>
      offer?.kind !== 'ask' || offer.appendTo === null || place === null || !canAppend(item)
        ? undefined
        : actionFor(item, 'append', intl.formatMessage({ id: 'libraryPlay.add' }, { name: item.name, place: place.name }), () =>
            void run(item, 'append', (client) => append(client, item, place)),
          ),
    nextAction: (item) =>
      item.kind !== 'music' || offer?.kind !== 'ask' || offer.appendTo === null || place === null
        ? undefined
        : actionFor(item, 'next', intl.formatMessage({ id: 'libraryPlay.addNext' }, { name: item.name, place: place.name }), () =>
            void run(item, 'next', (client) => append(client, item, place, true)),
          ),
    dialog: (
      <LibraryPlayDialog
        view={isDismissed ? null : view}
        pending={busy && !isChecking ? (busy.verb === 'play' ? 'play' : 'append') : null}
        isActionPaused={engineWait.secondsLeft > 0}
        onPlayNow={(question) => play(question.item, question.place, new Set(question.ending.map(({ session }) => session.id)))}
        onAppend={(question) => void run(question.item, 'append', (client) => append(client, question.item, question.place))}
        onClose={() => {
          if (isChecking) dismiss(true);
          else setView(null);
        }}
      />
    ),
  };
}
