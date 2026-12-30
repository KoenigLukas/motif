import { type PlaybackSession, type RepeatMode, withReceivedAt } from '../api';

/** How long an accepted wish still covers reads that do not show it yet, such as a phone's state on its way. */
export const WISH_HOLD_MS = 5_000;

/** What the user can ask of a playback and see at once (ADR 0145). */
export interface WishValues {
  readonly sourceStatus: 'connected' | 'paused';
  readonly repeatMode: RepeatMode;
}
type WishField = keyof WishValues;
export type Wish = { readonly [F in WishField]: { readonly field: F; readonly value: WishValues[F] } }[WishField];

/** How a request for a wish went; null when it was refused or got no answer. */
export interface WishAnswer {
  /** The playback as the server gave it with the answer, or as it was read instead. */
  readonly session: PlaybackSession;
  /** The server took the request. Its answer may still show the old state: a phone's follows as an event. */
  readonly accepted: boolean;
}
export type SendWish = (wish: Wish) => Promise<WishAnswer | null>;

interface WishRun {
  wanted: Partial<WishValues>;
  /** What the server has taken so far of the run. */
  sent: Partial<WishValues>;
  isRunning: boolean;
  /** Per answered field: reads up to this incarnation are older than the answer. None while the request is on its way. */
  coversUpTo: Partial<Record<WishField, number>>;
  timer: number | undefined;
}

export interface PlaybackWishes {
  readonly subscribe: (listener: () => void) => () => void;
  /** Changes with every change of a wish. */
  readonly version: () => number;
  /** The playback as the user wants it: the read one with the wishes on top; the same object while nothing differs. */
  readonly show: (session: PlaybackSession) => PlaybackSession;
  /** The playback as it was read, for a shown one. */
  readonly confirmed: (session: PlaybackSession) => PlaybackSession;
  /**
   * Shows the wish at once and sends it. One request per playback runs at a time and the last wish wins: null when a
   * run is on its way, which sends this one too. Resolves false when a wish was refused; what was read shows again then.
   */
  readonly want: (sessionId: string, wish: Wish, send: SendWish) => Promise<boolean> | null;
  /** Shows what was read again, before the refusal is told. */
  readonly drop: (sessionId: string) => void;
}

const FIELDS = ['sourceStatus', 'repeatMode'] as const;

function withWishes(session: PlaybackSession, wanted: Partial<WishValues>): PlaybackSession {
  const { sourceStatus, file } = session;
  if (session.lifecycle !== 'active' || (sourceStatus !== 'connected' && sourceStatus !== 'paused')) {
    return session;
  }
  const status = wanted.sourceStatus ?? sourceStatus;
  const repeatMode = wanted.repeatMode ?? file?.repeatMode;
  if (status === sourceStatus && repeatMode === file?.repeatMode) {
    return session;
  }
  // A phone names only the one of the two that fits its state; the button stays usable while the wish runs.
  const [done, next] = status === 'paused' ? ['pause', 'resume'] as const : ['resume', 'pause'] as const;
  const controls = status === sourceStatus ? undefined : session.controls?.map((control) => (control === done ? next : control));
  const shown = {
    ...session,
    sourceStatus: status,
    ...(controls ? { controls: [...new Set(controls)] } : {}),
    ...(file && repeatMode ? { file: { ...file, repeatMode } } : {}),
  };
  return withReceivedAt(shown, session);
}

export function createPlaybackWishes(): PlaybackWishes {
  const entries = new Map<string, WishRun>();
  const listeners = new Set<() => void>();
  const shownOf = new WeakMap<PlaybackSession, { readonly key: string; readonly shown: PlaybackSession }>();
  const readOf = new WeakMap<PlaybackSession, PlaybackSession>();
  let version = 0;

  const changed = () => {
    version += 1;
    listeners.forEach((listener) => listener());
  };
  const drop = (sessionId: string) => {
    const entry = entries.get(sessionId);
    if (!entry) return;
    window.clearTimeout(entry.timer);
    entries.delete(sessionId);
    changed();
  };

  const run = async (sessionId: string, entry: WishRun, send: SendWish): Promise<boolean> => {
    for (;;) {
      const field = FIELDS.find((name) => entry.wanted[name] !== undefined && entry.wanted[name] !== entry.sent[name]);
      if (field === undefined) break;
      const value = entry.wanted[field];
      const answer = await send({ field, value } as Wish).catch(() => null);
      // Refused, or dropped by the sender: later wishes were made on a state that never came.
      if (answer === null || entries.get(sessionId) !== entry) {
        if (entries.get(sessionId) === entry) drop(sessionId);
        return false;
      }
      entry.sent = { ...entry.sent, [field]: value };
      if (entry.wanted[field] === value) {
        const { session, accepted } = answer;
        const isShown = withWishes(session, { [field]: value }) === session;
        entry.coversUpTo = { ...entry.coversUpTo, [field]: accepted && !isShown ? session.incarnation : session.incarnation - 1 };
      }
    }
    entry.isRunning = false;
    entry.timer = window.setTimeout(() => drop(sessionId), WISH_HOLD_MS);
    changed();
    return true;
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    version: () => version,
    show: (session) => {
      const entry = entries.get(session.id);
      if (!entry) {
        return session;
      }
      const wanted = Object.fromEntries(
        FIELDS.filter((field) => session.incarnation <= (entry.coversUpTo[field] ?? Infinity)).map((field) => [field, entry.wanted[field]]),
      ) as Partial<WishValues>;
      const key = `${wanted.sourceStatus ?? ''}/${wanted.repeatMode ?? ''}`;
      const cached = shownOf.get(session);
      if (cached?.key === key) {
        return cached.shown;
      }
      const shown = withWishes(session, wanted);
      shownOf.set(session, { key, shown });
      if (shown !== session) readOf.set(shown, readOf.get(session) ?? session);
      return shown;
    },
    confirmed: (session) => readOf.get(session) ?? session,
    want: (sessionId, { field, value }, send) => {
      const known = entries.get(sessionId);
      if (known?.isRunning) {
        // Answered before and asked again: somebody else may have changed it since, so it is sent once more.
        if (known.coversUpTo[field] !== undefined) known.sent = { ...known.sent, [field]: undefined };
        known.wanted = { ...known.wanted, [field]: value };
        known.coversUpTo = { ...known.coversUpTo, [field]: undefined };
        changed();
        return null;
      }
      window.clearTimeout(known?.timer);
      const entry: WishRun = {
        wanted: { ...known?.wanted, [field]: value },
        sent: { ...known?.wanted, [field]: undefined },
        isRunning: true,
        coversUpTo: { ...known?.coversUpTo, [field]: undefined },
        timer: undefined,
      };
      entries.set(sessionId, entry);
      changed();
      return run(sessionId, entry, send);
    },
    drop,
  };
}
