import { useCallback, useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type ApiResult, type PlaybackSession, type RepeatMode, withReceivedAt } from '../../../api';
import type { Wish, WishAnswer } from '../../../session/playbackWishes';
import { useSession } from '../../../session/SessionContext';
import { announce, Message } from '../../../components';
import { useTurns } from '../../../hooks/useTurns';
import { apiErrorTexts, catalogueMessage } from '../../../errors';
import { placed } from '../originNames';
import { useLateNotice } from '../../shared/useLateNotice';
import { mayHaveRestarted, useNewestSession, useReceivedSession, type ReceivedSession } from '../FileSessionStale';
import { playbackAbilities } from './PlaybackBarAbilities';
import { queueText } from '../fileQueueText';
import { notConfirmedText, successText } from '../fileSessionText';
import { useRetryCountdown } from '../../account/useRetryCountdown';

/** Every request the bar sends to a playback; `seek` comes from the progress line (D-231). */
type ControlKind = WishKind | 'shuffle' | WaitingKind;
/** Shown at once, before the answer (ADR 0145). */
type WishKind = 'pause' | 'resume' | 'repeat';
/** Shown with the answer; the pressed key spins meanwhile. */
type WaitingKind = 'next' | 'previous' | 'seek';

const wishKind = (wish: Wish): WishKind =>
  wish.field === 'repeatMode' ? 'repeat' : wish.value === 'paused' ? 'pause' : 'resume';

/** What a request asks for, where its kind does not say it. */
interface ControlValue {
  readonly positionMs?: number;
  readonly repeatMode?: RepeatMode;
  readonly shuffle?: boolean;
}

/** Whether the playback offers this control now. */
function offers(session: PlaybackSession, kind: ControlKind): boolean {
  const can = playbackAbilities(session);
  return kind === 'pause' || kind === 'resume' ? can.toggle === kind : can[kind];
}

/** queue.md E1: names the speaker and says what may still be true. */
function unconfirmedText(intl: IntlShape, kind: Exclude<ControlKind, 'repeat' | 'shuffle'>, names: readonly string[], skips: 'file' | 'song'): string {
  const who =
    names.length > 0
      ? intl.formatList(names, { type: 'conjunction' })
      : intl.formatMessage({ id: 'shell.fileControl.aSpeaker' });
  const id =
    kind === 'pause'
      ? 'shell.fileControl.unconfirmedPause'
      : kind === 'resume'
        ? 'shell.fileControl.unconfirmedResume'
        : kind === 'seek'
          ? 'shell.fileControl.unconfirmedSeek'
          : skips === 'song'
            ? 'player.skip.unconfirmed'
            : 'shell.fileControl.unconfirmedNext';
  return intl.formatMessage({ id }, { who, count: Math.max(1, names.length) });
}

/** FR-PLAY-010: the last file with repeat off; the bar's Next is then disabled so a mis-tap cannot end playback. */
export function isLastFile(session: PlaybackSession): boolean {
  const file = session.file;
  return file !== undefined && file.repeatMode === 'off' && file.currentPosition >= file.itemCount - 1;
}

/** Shuffling needs two files; switching it off always works. */
export function hasTooFewToShuffle(session: PlaybackSession): boolean {
  const { file } = session;
  return file !== undefined && !file.shuffle && file.itemCount < 2;
}

/**
 * Whether a request still applies to a freshly read session (E2): Next and Previous only for the same
 * file of the same queue, when it cannot have started again meanwhile, and Next never as the end of
 * playback; a seek only within the same current file, whose length is still known; Repeat
 * only while nobody else has changed it, and Shuffle while it is not yet as asked for.
 */
function controlStillApplies(kind: ControlKind, received: ReceivedSession, fresh: PlaybackSession, { positionMs = 0, shuffle = false }: ControlValue): boolean {
  const before = received.session;
  if (!offers(fresh, kind)) {
    return false;
  }
  if (kind === 'seek') {
    const duration = fresh.file?.mediaDurationMs;
    return (
      fresh.file?.currentPosition === before.file?.currentPosition &&
      fresh.file?.currentFileName === before.file?.currentFileName &&
      duration != null &&
      positionMs < duration
    );
  }
  if (kind === 'pause' || kind === 'resume') {
    return true;
  }
  if (kind === 'repeat') {
    return fresh.file?.repeatMode === before.file?.repeatMode;
  }
  if (kind === 'shuffle') {
    return fresh.file?.shuffle !== shuffle && !hasTooFewToShuffle(fresh);
  }
  return (
    !mayHaveRestarted(received, fresh, Date.now()) &&
    !(kind === 'next' && isLastFile(fresh)) &&
    fresh.file?.currentPosition === before.file?.currentPosition &&
    fresh.file?.itemCount === before.file?.itemCount &&
    phoneSong(fresh) === phoneSong(before)
  );
}

/**
 * `removed`: the controls are gone for good (E3, E4, E5, E6). `unconfirmed` is E1 (warning);
 * `other` covers E2 and the rest (danger).
 */
export interface FileControlError {
  readonly kind: 'unconfirmed' | 'removed' | 'other';
  readonly text: string;
  /** The session state the line was raised at; a different state clears it. */
  readonly at?: string;
  /** A rate-limit line: shown only while its pause runs. */
  readonly waits?: boolean;
}

/** The song of a phone; it changes without a new incarnation (D-237). Empty for a file. */
function phoneSong({ bluetoothTrack }: PlaybackSession): string {
  return bluetoothTrack ? JSON.stringify([bluetoothTrack.title, bluetoothTrack.artist]) : '';
}

function stateKey(session: PlaybackSession): string {
  return `${session.incarnation}/${session.lifecycle}/${session.sourceStatus}/${phoneSong(session)}`;
}

export interface FileControl {
  /** The request a key spins for; what shows at once never is one. */
  readonly pending: WaitingKind | null;
  /** A request runs, also one whose result shows already. */
  readonly isSending: boolean;
  readonly error: FileControlError | null;
  /** E9: seconds left of a rate-limit pause; 0 when none runs. */
  readonly waitSeconds: number;
  /** Pause or Resume, whichever the session offers. */
  readonly press: () => void;
  /** The next repeat mode asked for (QU-15). */
  readonly setRepeat: (mode: RepeatMode) => void;
  /** Shuffle as asked for, or as read. */
  readonly isShuffled: boolean;
  readonly pressShuffle: () => void;
  /** Next file (FR-PLAY-010). */
  readonly pressNext: () => void;
  /** Back to the start of the file, or to the one before (FR-AUDIO-017). */
  readonly pressPrevious: () => void;
  /** Moves the current file to `positionMs` (D-231); settles once the answer is shown. */
  readonly seek: (positionMs: number) => Promise<void>;
}

/**
 * Pause, Resume, Next, Previous, Repeat, Shuffle and a seek from the bar (queue.md QU-15, QU-4, D-231): one request at a time.
 * Pause, Resume, Repeat and the Shuffle button show at once and go back when they are refused (ADR 0145); the answer to the others is
 * shown by the shell's re-read. A press during one of those takes its turn. A stale incarnation is re-read and retried
 * once while the action still applies (E2).
 */
export function useFileControl(session: PlaybackSession): FileControl {
  const intl = useIntl();
  const { api, shellReads, refreshMe, wishes } = useSession();
  const [pending, setPending] = useState<WaitingKind | null>(null);
  const [isWishing, setIsWishing] = useState(false);
  /** The shuffle state asked for, until its answer is read. */
  const [wantedShuffle, setWantedShuffle] = useState<boolean | null>(null);
  const wantedShuffleRef = useRef<boolean | null>(null);
  const lastWish = useRef<WishKind>('pause');
  const takeTurn = useTurns();
  const [error, setError] = useState<FileControlError | null>(null);
  const countdown = useRetryCountdown();
  const pendingRef = useRef(false);
  const latest = useRef(session);
  const received = useReceivedSession(wishes.confirmed(session));
  const { newest, note } = useNewestSession(wishes.confirmed(session));
  const late = useLateNotice();
  useEffect(() => {
    latest.current = session;
  });

  // A newer incarnation or state than the one the line was raised at means the session moved on:
  // an E1 or E2 line no longer describes it.
  // E9: the rate-limit line goes with its pause. Both are derived, not stored.
  const key = stateKey(session);
  const { clear } = countdown;
  const shown =
    error === null ||
    (error.kind !== 'removed' && error.at !== key) ||
    (error.waits === true && countdown.secondsLeft === 0)
      ? null
      : error;

  const wantShuffle = useCallback((next: boolean | null) => {
    wantedShuffleRef.current = next;
    setWantedShuffle(next);
  }, []);

  /** One request with its stale retry; its caller holds the turn. Null: refused, or no answer. */
  const request = useCallback((kind: ControlKind, value: ControlValue = {}): Promise<WishAnswer | null> => {
    if (api === null) {
      return Promise.resolve(null);
    }
    const { positionMs = 0, repeatMode = 'off', shuffle = false } = value;
    const isWish = kind === 'pause' || kind === 'resume' || kind === 'repeat';
    setError(null);
    clear();
    const sendShuffle = async (target: PlaybackSession): Promise<ApiResult<PlaybackSession>> => {
      const { file } = target;
      const result = await callApi(() =>
        api.client.POST('/playback/sessions/{sessionId}/queue', {
          params: { path: { sessionId: target.id } },
          body: { incarnation: target.incarnation, queueRevision: file?.queueRevision ?? 0, edit: { op: 'shuffle', enabled: shuffle } },
        }),
      );
      if (!result.ok) return result;
      const { incarnation, queueRevision, shuffle: isOn } = result.data;
      const shuffled = { ...target, incarnation, ...(file ? { file: { ...file, queueRevision, shuffle: isOn } } : {}) };
      return { ...result, data: withReceivedAt(shuffled, target) };
    };
    const send = (target: PlaybackSession): Promise<ApiResult<PlaybackSession>> =>
      kind === 'shuffle' ? sendShuffle(target) : callApi(() =>
        kind === 'repeat'
          ? api.client.PUT('/playback/sessions/{sessionId}/repeat', {
              params: { path: { sessionId: target.id } },
              body: { incarnation: target.incarnation, mode: repeatMode },
            })
        : kind === 'seek'
          ? api.client.POST('/playback/sessions/{sessionId}/seek', {
              params: { path: { sessionId: target.id } },
              body: { incarnation: target.incarnation, positionMs },
            })
          : api.client.POST(`/playback/sessions/{sessionId}/${kind}`, {
              params: { path: { sessionId: target.id } },
              body:
                kind === 'next' && target.file !== undefined
                  ? { incarnation: target.incarnation, queueRevision: target.file.queueRevision }
                  : { incarnation: target.incarnation },
            }),
      );
    // A superseded read (`true`) says nothing about the state: a retry would send the stale incarnation
    // again, and an error line would vanish as soon as the newer read lands (C6.12 D-7). Read again.
    const readSessions = async () => {
      let read = await shellReads.sessions();
      for (let again = 0; read === true && again < 2 && late.isHere(); again += 1) {
        read = await shellReads.sessions();
      }
      return read;
    };
    return (async () => {
      let current = newest.current;
      const beforeRead: ReceivedSession =
        received.current?.session === current ? received.current : { session: current, at: Date.now() };
      let result = await send(current);
      let next: FileControlError | null = null;
      let isApplied = true;
      let waitFor = 0;
      const isStale = (code: string | null | undefined) =>
        code === 'stale_incarnation' || ((kind === 'next' || kind === 'shuffle') && code === 'stale_queue_revision');
      if (!result.ok && result.error.status === 409 && isStale(result.error.code)) {
        const reread = await readSessions();
        if (typeof reread !== 'boolean' && !reread.ok) {
          // The re-read failed: say so instead of staying silent.
          next = { kind: 'other', text: catalogueMessage(intl, 'stale_incarnation') };
        } else {
          const items = typeof reread === 'boolean' ? [newest.current] : reread.data.items;
          const fresh = items.find((item) => item.id === current.id);
          if (fresh !== undefined) note(fresh);
          // Retry once only while the action still applies; otherwise the re-read state shows.
          if (fresh !== undefined && controlStillApplies(kind, beforeRead, fresh, value)) {
            current = fresh;
            result = await send(current);
            if (!result.ok && isStale(result.error.code)) {
              next = { kind: 'other', text: catalogueMessage(intl, 'stale_incarnation') };
            }
          } else {
            if (
              (kind === 'next' || kind === 'previous') &&
              fresh !== undefined &&
              offers(fresh, kind) &&
              fresh.file?.currentPosition === current.file?.currentPosition &&
              phoneSong(fresh) === phoneSong(current)
            ) {
              // The same file, but the request was not sent again: say why nothing happened (as on the page).
              next = { kind: 'other', text: catalogueMessage(intl, 'stale_incarnation') };
            } else if (
              fresh !== undefined &&
              offers(fresh, kind) &&
              ((kind === 'shuffle' && fresh.file?.shuffle !== shuffle) || (kind === 'repeat' && fresh.file?.repeatMode !== repeatMode))
            ) {
              // The button goes back to another state than the one asked for: never without a word.
              next = { kind: 'other', text: catalogueMessage(intl, 'stale_incarnation') };
            }
            isApplied = false;
            result = { ok: true, data: fresh ?? current, status: 200 };
          }
        }
      }
      if (result.ok) note(result.data);
      const isRefused = !result.ok || next !== null;
      // What was read shows again before the refusal is told.
      if (isWish && isRefused) wishes.drop(current.id);
      if (kind === 'shuffle' && isRefused) wantShuffle(null);
      if (!result.ok && next === null) {
        const { error: failure } = result;
        if (failure.code === 'phone_no_response') {
          // FR-AUDIO-023: the phone did not react, not a speaker.
          next = { kind: 'unconfirmed', text: apiErrorTexts(intl, failure).message };
        } else if (kind !== 'shuffle' && (failure.status === 502 || failure.status === 504)) {
          const names = (failure.details.speakerIds ?? []).flatMap((id) => {
            const name = current.members.find((member) => member.speaker.id === id)?.speaker.name;
            return name ? [name] : [];
          });
          next = { kind: 'unconfirmed', text: kind === 'repeat' ? notConfirmedText(intl, kind, names) : unconfirmedText(intl, kind, names, playbackAbilities(current).skips) };
        } else if (failure.status === 404) {
          next = { kind: 'removed', text: intl.formatMessage({ id: 'shell.stop.ended' }) };
        } else if (failure.status === 403) {
          next = { kind: 'removed', text: catalogueMessage(intl, 'forbidden') };
          await refreshMe();
        } else if (failure.code === 'session_not_active') {
          next = { kind: 'removed', text: catalogueMessage(intl, 'session_not_active') };
        } else if (failure.code === 'wrong_source') {
          next = { kind: 'removed', text: catalogueMessage(intl, 'wrong_source') };
        } else if (failure.code === 'rate_limited') {
          waitFor = failure.details.retryAfterSeconds ?? 1;
          next = { kind: 'other', text: intl.formatMessage({ id: 'shell.fileControl.rateLimited' }, { seconds: waitFor }), waits: true };
        } else {
          next = { kind: 'other', text: apiErrorTexts(intl, failure).message };
        }
      }
      // The shell shows what the server returns: re-read on every answer.
      const final = await readSessions();
      const seen =
        typeof final !== 'boolean' && final.ok
          ? final.data.items.find((item) => item.id === current.id)
          : undefined;
      if (seen !== undefined) note(seen);
      if (!late.isHere()) {
        if (next !== null) {
          late.report(current, { variant: next.kind === 'unconfirmed' ? 'warning' : 'danger', title: next.text }, () => undefined);
        }
      } else {
        setError(next === null ? null : { ...next, at: stateKey(seen ?? newest.current) });
        if (waitFor > 0) {
          countdown.start(waitFor);
        }
      }
      return isRefused || !result.ok ? null : { session: result.data, accepted: isApplied };
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- countdown.start and clear are stable
  }, [api, intl, late, refreshMe, shellReads, wishes, clear, received, newest, note, countdown.start, wantShuffle]);

  const run = useCallback(
    async (kind: WaitingKind, positionMs = 0): Promise<void> => {
      if (pendingRef.current || !offers(latest.current, kind) || (kind === 'next' && isLastFile(latest.current))) {
        return;
      }
      pendingRef.current = true;
      setPending(kind);
      try {
        // Next never ends the playback from the bar, also when a Repeat before it was refused (QU-15).
        await takeTurn(async () => {
          if (kind === 'next' && isLastFile(newest.current)) {
            setError((shown) => shown ?? { kind: 'other', text: catalogueMessage(intl, 'stale_incarnation'), at: stateKey(latest.current) });
            return;
          }
          await request(kind, { positionMs });
        });
      } finally {
        pendingRef.current = false;
        setPending(null);
      }
    },
    [intl, newest, takeTurn, request],
  );
  const wish = useCallback((next: Wish) => {
    if (api === null || pendingRef.current) {
      return;
    }
    lastWish.current = wishKind(next);
    const running = wishes.want(latest.current.id, next, (asked) =>
      takeTurn(() => request(wishKind(asked), asked.field === 'repeatMode' ? { repeatMode: asked.value } : {})),
    );
    if (running) {
      setIsWishing(true);
      void running.then((isDone) => {
        setIsWishing(false);
        const now = latest.current;
        const said = isDone && late.isHere() ? successText(intl, lastWish.current, now, now) : null;
        if (said) announce(said);
      });
    }
  }, [api, intl, late, wishes, takeTurn, request]);
  const press = useCallback(() => {
    const { toggle } = playbackAbilities(latest.current);
    if (toggle !== null) {
      wish({ field: 'sourceStatus', value: toggle === 'pause' ? 'paused' : 'connected' });
    }
  }, [wish]);
  const setRepeat = useCallback(
    (mode: RepeatMode) => {
      if (playbackAbilities(latest.current).repeat) wish({ field: 'repeatMode', value: mode });
    },
    [wish],
  );
  /** As in the queue (QU-7a): the last press wins, and the new order is the server's. */
  const pressShuffle = useCallback(() => {
    const shown = latest.current;
    const isRunning = wantedShuffleRef.current !== null;
    if (api === null || pendingRef.current || !playbackAbilities(shown).shuffle || (!isRunning && hasTooFewToShuffle(shown))) {
      return;
    }
    wantShuffle(!(wantedShuffleRef.current ?? shown.file?.shuffle));
    if (isRunning) {
      return;
    }
    void (async () => {
      let sent: boolean | null = null;
      while (wantedShuffleRef.current !== null && wantedShuffleRef.current !== sent) {
        const asked: boolean = wantedShuffleRef.current;
        sent = asked;
        const answer = await takeTurn(() => request('shuffle', { shuffle: asked }));
        // A refusal has put the button back; a press after it started a run of its own.
        if (answer === null) return;
        if (!answer.accepted) {
          wantShuffle(null);
          return;
        }
      }
      wantShuffle(null);
      if (sent !== null && late.isHere()) {
        const T = queueText(intl);
        announce(sent ? T.SHUFFLED_ON_TEXT : T.SHUFFLED_OFF_TEXT);
      }
    })();
  }, [api, intl, late, takeTurn, request, wantShuffle]);
  const pressNext = useCallback(() => void run('next'), [run]);
  const pressPrevious = useCallback(() => void run('previous'), [run]);
  const seek = useCallback((positionMs: number) => run('seek', positionMs), [run]);

  return {
    pending,
    isSending: pending !== null || isWishing || wantedShuffle !== null,
    error: shown,
    waitSeconds: countdown.secondsLeft,
    press,
    setRepeat,
    isShuffled: wantedShuffle ?? session.file?.shuffle ?? false,
    pressShuffle,
    pressNext,
    pressPrevious,
    seek,
  };
}

/** The failed Pause or Resume of the bar or a card, with Open playback (QU-15). */
export function FileControlAlert({
  session,
  control,
  place,
  onDismiss,
}: {
  readonly session: Pick<PlaybackSession, 'id'>;
  readonly control: FileControl;
  /** Named in front of the words where the playback is not the one on screen. */
  readonly place?: string | undefined;
  readonly onDismiss?: () => void;
}) {
  const intl = useIntl();
  const navigate = useNavigate();
  if (control.error === null) {
    return null;
  }
  return (
    <Message
      variant={control.error.kind === 'unconfirmed' ? 'warning' : 'danger'}
      title={placed(place, control.error.text)}
      action={{
        label: intl.formatMessage({ id: 'shell.playbackBar.openPlayback' }),
        onPress: () => void navigate(`/playback/${session.id}`),
      }}
      onDismiss={onDismiss}
    />
  );
}
