import { useCallback, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type MemberStopResult, type PlaybackSession, type TargetKind } from '../../../api';
import { apiErrorTexts, type ErrorTexts, type NormalizedApiError } from '../../../errors';
import { useLiveRead } from '../../../hooks/useLiveRead';
import { useResource } from '../../../hooks/useResource';
import { useSession } from '../../../session/SessionContext';
import { readPlaces, type PlacesAndSpeakersRead } from '../../libraries/play';
import { useLateNotice } from '../../shared/useLateNotice';
import { playbackPlaces, takenPlaybacks, type PlaceRow, type TakenPlayback } from './playbackPlaces';

export interface PlaybackPlacesOptions {
  readonly session: PlaybackSession;
  /**
   * The playback changed: its owner reads it again. The session in an answer is older than what a live
   * read may show by then, because the server builds it before it waits for the nodes.
   */
  readonly onChanged: () => Promise<unknown>;
  /** Once: a place was taken out and the playback now belongs to a place this user may not use. */
  readonly onHandedOver: () => void;
  /** A request found no such playback. */
  readonly onSessionGone: () => void;
  /** The speakers taken out that answered `unconfirmed` or `refused`. */
  readonly onUnreleased: (members: readonly MemberStopResult[]) => void;
}

/** The message under a row. `inUse`: a playback that cannot be taken over holds a speaker of the place. */
export type PlaceError = { readonly kind: 'inUse' } | { readonly kind: 'failed'; readonly texts: ErrorTexts };

export interface TakeoverQuestion {
  readonly row: PlaceRow;
  readonly playbacks: readonly TakenPlayback[];
}

export interface PlaybackPlaces {
  readonly status: 'loading' | 'error' | 'ready';
  readonly error: NormalizedApiError | null;
  readonly retry: () => void;
  /** Empty until the lists are read. */
  readonly rows: readonly PlaceRow[];
  /** The row whose request runs; no other request starts meanwhile. */
  readonly pending: string | null;
  /** By row key. A key without a row: the place has gone. */
  readonly errors: ReadonlyMap<string, PlaceError>;
  readonly question: TakeoverQuestion | null;
  /** The press of a row's button: adds or takes out. A `blocked` row does nothing. */
  readonly toggle: (row: PlaceRow) => void;
  readonly confirm: () => void;
  readonly cancel: () => void;
}

interface Asked {
  readonly key: string;
  readonly sessionIds: readonly string[];
}

/** A row's error and what the row showed when it came; null until it has been drawn. */
interface PlaceFailure {
  readonly error: PlaceError;
  readonly shown: string | null;
}

/** What a row shows of its place: a change of it makes the row's error out of date. */
const stateOfRow = ({ state, action, blocked }: PlaceRow) => `${state.kind} ${action} ${blocked}`;

/** An error goes once its row shows something else; one without a row stays. */
function current(failures: ReadonlyMap<string, PlaceFailure>, rows: readonly PlaceRow[]): ReadonlyMap<string, PlaceFailure> {
  let next: Map<string, PlaceFailure> | null = null;
  for (const [key, { error, shown }] of failures) {
    const row = rows.find((candidate) => candidate.key === key);
    if (!row || shown === stateOfRow(row)) continue;
    next ??= new Map(failures);
    if (shown === null) next.set(key, { error, shown: stateOfRow(row) });
    else next.delete(key);
  }
  return next ?? failures;
}

interface Request {
  readonly key: string;
  readonly target: { readonly kind: TargetKind; readonly id: string };
}

const NO_ROWS: readonly PlaceRow[] = [];

/**
 * The places of one playback and the requests that change them (addPlaybackTarget,
 * removePlaybackTarget; FR-PLAY-013, D-245). Its owner is keyed by the session ID.
 */
export function usePlaybackPlaces(options: PlaybackPlacesOptions): PlaybackPlaces {
  const { session, onChanged, onHandedOver, onSessionGone, onUnreleased } = options;
  const intl = useIntl();
  const { api, sessions, refreshSessions, held } = useSession();
  const late = useLateNotice();
  const { state, retry, refresh } = useResource<PlacesAndSpeakersRead>(
    async (signal) => (api ? readPlaces(api, signal) : noClient()),
    held.list('places'),
  );
  useLiveRead({ resourceTypes: ['room', 'speakerGroup', 'speaker', 'playbackSession', 'rights'], read: refresh });

  const [pending, setPending] = useState<string | null>(null);
  const running = useRef(false);
  const [failures, setFailures] = useState<ReadonlyMap<string, PlaceFailure>>(new Map());
  const [asked, setAsked] = useState<Asked | null>(null);
  const [isHandedOver, setHandedOver] = useState(false);

  const read = state.status === 'ready' ? state.data : null;
  const rows = useMemo(() => {
    if (!read) return NO_ROWS;
    const listed = playbackPlaces(session, read, sessions);
    return isHandedOver ? listed.map((row): PlaceRow => ({ ...row, action: null, blocked: null })) : listed;
  }, [read, session, sessions, isHandedOver]);

  const stillShown = current(failures, rows);
  if (stillShown !== failures) setFailures(stillShown);
  const errors = useMemo(() => new Map([...stillShown].map(([key, { error }]) => [key, error])), [stillShown]);

  // A question whose row has gone or cannot be added any more is over, and does not come back by itself.
  if (asked && read && rows.find(({ key }) => key === asked.key)?.action !== 'add') setAsked(null);
  const askedRow = asked ? rows.find(({ key }) => key === asked.key) : undefined;
  const question = useMemo<TakeoverQuestion | null>(
    () =>
      asked && askedRow && read
        ? { row: askedRow, playbacks: takenPlaybacks(askedRow.speakers, session, sessions, asked.sessionIds, read.roomNames) }
        : null,
    [asked, askedRow, read, session, sessions],
  );

  const show = useCallback(
    (key: string, error: NormalizedApiError, placeError?: PlaceError) => {
      const texts = apiErrorTexts(intl, error);
      late.report(
        session,
        { variant: 'error', title: texts.message, ...(texts.recovery ? { body: texts.recovery } : {}) },
        () => setFailures((before) => new Map(before).set(key, { error: placeError ?? { kind: 'failed', texts }, shown: null })),
      );
    },
    [intl, late, session],
  );

  /** Either the place or the playback is gone: both are read again before saying which. */
  const findGone = async (key: string, error: NormalizedApiError) => {
    if (!api) return;
    const [, now] = await Promise.all([
      refresh(),
      callApi(() => api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId: session.id } } })),
    ]);
    if (!late.isSameUser()) return;
    if (!now.ok && now.error.code === 'not_found') {
      onSessionGone();
      return;
    }
    await onChanged();
    show(key, error);
  };

  const run = async (key: string, request: () => Promise<void>) => {
    if (running.current) return;
    running.current = true;
    setPending(key);
    setFailures((before) => {
      const rest = new Map(before);
      rest.delete(key);
      return rest;
    });
    await request();
    running.current = false;
    setPending(null);
  };

  /** `confirmed`: the playbacks the user was asked about; no other one loses speakers. */
  const add = ({ key, target }: Request, confirmed: readonly string[] | null) =>
    run(key, async () => {
      if (!api) return;
      const result = await callApi(() =>
        api.client.POST('/playback/sessions/{sessionId}/targets', {
          params: { path: { sessionId: session.id } },
          body: confirmed ? { target, takeOver: true, takeOverSessionIds: [...confirmed] } : { target, takeOver: false },
        }),
      );
      if (!late.isSameUser()) return;
      if (result.ok) {
        // A change succeeded: what an earlier one said about another row is over.
        setFailures(new Map());
        await Promise.all([onChanged(), refresh()]);
        return;
      }
      const { error } = result;
      if (error.kind === 'catalogue' && error.code === 'speaker_busy') {
        // The lists behind the question or the note may be older than the answer.
        void refresh();
        void refreshSessions();
        const sessionIds = error.details.sessionIds ?? [];
        if (sessionIds.length === 0) show(key, error, { kind: 'inUse' });
        // Nobody is left to ask once the view has gone: the refusal is told instead.
        else if (late.isHere()) setAsked({ key, sessionIds });
        else show(key, error);
        return;
      }
      if (error.kind === 'catalogue' && error.code === 'not_found') await findGone(key, error);
      else show(key, error);
    });

  const takeOut = ({ key, target }: Request) =>
    run(key, async () => {
      if (!api) return;
      const result = await callApi(() =>
        api.client.POST('/playback/sessions/{sessionId}/targets/remove', {
          params: { path: { sessionId: session.id } },
          body: { target },
        }),
      );
      if (!late.isSameUser()) return;
      if (!result.ok) {
        if (result.error.kind === 'catalogue' && result.error.code === 'not_found') await findGone(key, result.error);
        else show(key, result.error);
        return;
      }
      const unreleased = result.data.members.filter((member) => member.result !== 'confirmed');
      if (unreleased.length > 0) onUnreleased(unreleased);
      setFailures(new Map());
      if (!result.data.session) {
        setHandedOver(true);
        onHandedOver();
        void refresh();
        return;
      }
      await Promise.all([onChanged(), refresh()]);
    });

  const toggle = (row: PlaceRow) => {
    if (question || row.action === null || row.blocked !== null) return;
    const request: Request = { key: row.key, target: { kind: row.kind, id: row.id } };
    void (row.action === 'add' ? add(request, null) : takeOut(request));
  };
  const confirm = () => {
    if (!question || !asked) return;
    const { key, kind, id } = question.row;
    setAsked(null);
    void add({ key, target: { kind, id } }, asked.sessionIds);
  };
  const cancel = () => setAsked(null);

  return {
    status: state.status,
    error: state.status === 'error' ? state.error : null,
    retry,
    rows,
    pending,
    errors,
    question,
    toggle,
    confirm,
    cancel,
  };
}
