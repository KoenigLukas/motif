import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { FormattedMessage, useIntl } from 'react-intl';
import { useLocation } from 'react-router';
import { type ApiResult, callApi, noClient, serverNow, type PlaybackSession, type StopResult } from '../../api';
import { useSession, useWishedPlayback } from '../../session/SessionContext';
import { Alert, ErrorAlert, Link, SkeletonList, SpeakerCabinet } from '../../components';
import type { Light } from '../../theme';
import { isMissingError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { mainHeading } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { MissingItemState } from '../shared/MissingItemState';
import { originNameOf } from './originNames';
import { OriginSymbol } from './OriginSymbol';
import type { ReceivedSession } from './FileSessionStale';
import { SESSION_SLOTS, type SessionSlotContext } from './PlaybackSessionSlots';
import { PlainPlayer } from './player/PlainPlayer';
import { QueueLines, SheetKey } from './player/PlayerKeys';
import { PlayerSheet } from './player/PlayerSheet';
import { SongKeys } from './player/SongKeys';
import { SleepKey } from './player/SleepKey';
import { SessionSpeakers } from './player/SessionSpeakers';
import { useIsPhonePlayer, useMovableHost } from './player/usePlayerPlaces';
import {
  endedByItself,
  type EndedReason,
  endedReasonOf,
  endedText,
  inferEndedReason,
  type Origin,
  playSheetPath,
  sessionHeading,
  sourceKindLabel,
  startedLine,
} from './sessionText';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './player/Playing.module.css';

/** What the origin read tells the view: whether Play again is possible (PB-16). */
interface OriginInfo {
  readonly use: boolean;
  readonly idle: boolean;
}

/** Router state a start may pass, so the view renders from the `201` without loading (PB-8, SP-12). */
interface SessionRouteState {
  readonly playbackSession?: PlaybackSession;
  /** start-playback E13: "Playback did start." when the sheet found the session after no answer. */
  readonly startNote?: string;
}

/** PB-8, PB-18, E2: the full page for an unknown, hidden or malformed session; no forbidden page. */
export function MissingSession() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'playback.session.titleNotFound' }));
  return (
    <MissingItemState
      listHref="/playback"
      listLabel={intl.formatMessage({ id: 'playback.session.goToPlayback' })}
      message={intl.formatMessage({ id: 'playback.session.notFound' })}
    />
  );
}

/** The same status again must change the live region, or it is not read out: a no-break space differs. */
function repeatable(shown: string, text: string): string {
  return shown === text ? `${text}\u00a0` : text;
}

/**
 * Queue QU-6: judges once, when the end of the playback is first seen (`stopping`, `ending` or a
 * `404`), whether the last file was over, and keeps that judgement until the view closes.
 */
function useOwnEnd() {
  const lastActive = useRef<ReceivedSession | null>(null);
  const judged = useRef<boolean | null>(null);
  const [byItself, setByItself] = useState(false);
  // PB-16 (D-207, D-224): the last `endReason` read while the session was stopping or ending. The
  // server keeps no record of an ended session, so it lives in memory for this open view only.
  const lastReason = useRef<EndedReason | null>(null);

  const judge = useCallback((): boolean => {
    if (judged.current === null) {
      judged.current = endedByItself(lastActive.current, Date.now());
      setByItself(judged.current);
    }
    return judged.current;
  }, []);
  /** Every session read or answer, as it arrives. */
  const note = useCallback(
    (session: PlaybackSession) => {
      if (session.lifecycle === 'active') {
        lastActive.current = { session, at: Date.now() };
      } else if (session.lifecycle !== 'starting') {
        judge();
        if (session.endReason) {
          lastReason.current = endedReasonOf(session.endReason, session.source);
        }
      }
    },
    [judge],
  );
  /** This tab's Stop: the end is a stop. */
  const markStopped = useCallback(() => {
    judged.current = false;
    setByItself(false);
  }, []);
  /**
   * The ended reason at the moment the end is seen (called from event handlers only): the server's
   * `endReason` when this view read one, else what the last reads prove.
   */
  const reasonNow = useCallback(
    (last: PlaybackSession | null, how: 'not_found' | 'ending'): EndedReason => {
      const ownEnd = judge();
      return lastReason.current ?? (ownEnd ? 'finished' : inferEndedReason(last, how, serverNow()));
    },
    [judge],
  );
  return { byItself, note, markStopped, reasonNow };
}

/**
 * PB-16: the origin read by kind, for Play again only (the name is `originName`, D-206). It runs
 * once the view has ended, and again on an event for the origin and on `rights`.
 */
function useOriginRead(origin: Origin | null, active: boolean) {
  const { api } = useSession();
  const [info, setInfo] = useState<OriginInfo | null>(null);
  const kind = origin?.kind;
  const id = origin?.id;

  const read = useCallback(async (): Promise<ApiResult<unknown>> => {
    if (!active || !kind || !id) {
      return { ok: true, status: 200, data: null };
    }
    if (!api) {
      return noClient();
    }
    const result =
      kind === 'speaker'
        ? await callApi(() =>
            api.client.GET('/speakers/{speakerId}', { params: { path: { speakerId: id } } }),
          )
        : kind === 'room'
          ? await callApi(() => api.client.GET('/rooms/{roomId}', { params: { path: { roomId: id } } }))
          : await callApi(() =>
              api.client.GET('/speaker-groups/{speakerGroupId}', {
                params: { path: { speakerGroupId: id } },
              }),
            );
    if (result.ok) {
      setInfo({
        use: result.data.rights.use,
        idle: result.data.playback.state === 'idle',
      });
    } else if (result.error.code === 'not_found') {
      // Hidden or deleted: keep the name the screen holds, but never offer Play again (PB-16).
      setInfo((previous) => (previous ? { ...previous, use: false, idle: false } : null));
    }
    return result;
  }, [api, kind, id, active]);

  useLiveRead({
    resourceTypes: ['speaker', 'room', 'speakerGroup', 'rights'],
    match: (event) =>
      active &&
      (event.resourceType === 'rights' ||
        event.resourceId === undefined ||
        (event.resourceType === kind && event.resourceId === id)),
    read,
  });

  return { info, refresh: read };
}

/** PB-12: names of skipped speakers, from the members and the speakers the user may read. */
function useSkippedNames(session: PlaybackSession | null): ReadonlyMap<string, string> {
  const { api } = useSession();
  const [listed, setListed] = useState<ReadonlyMap<string, string>>(new Map());
  const key = session?.skippedSpeakerIds.join(',') ?? '';
  useEffect(() => {
    if (!key || !api) {
      return;
    }
    const controller = new AbortController();
    void callApi(() => api.client.GET('/speakers', { signal: controller.signal })).then((result) => {
      if (result.ok && !controller.signal.aborted) {
        setListed(new Map(result.data.items.map((speaker) => [speaker.id, speaker.name])));
      }
    });
    return () => controller.abort();
  }, [key, api]);
  return useMemo(() => {
    const names = new Map(listed);
    for (const member of session?.members ?? []) {
      names.set(member.speaker.id, member.speaker.name);
    }
    return names;
  }, [listed, session]);
}

export interface PlaybackSessionViewProps {
  readonly sessionId: string;
  /** The playback as the page already knows it, so the view never starts empty. */
  readonly listed: PlaybackSession | null;
  /** The light of the playback, for its sheets. */
  readonly light: Light | null;
  /** Where the queue stands on a computer. */
  readonly queuePlace: HTMLElement | null;
  /** The first read found no such playback (PB-8, PB-18): the whole page says so. */
  readonly onMissing: (sessionId: string) => void;
}

/**
 * One playback on Playing (CD5 playback-sessions PB-8 to PB-19): its place, song, keys, volume and speakers.
 * Its key is the session ID, so an ended view or a stop result ends with the choice. On a phone the
 * speakers and the queue open in sheets; both stay mounted, so a request outlives a closed sheet.
 */
export function PlaybackSessionView({ sessionId, listed, light, queuePlace, onMissing }: PlaybackSessionViewProps) {
  const intl = useIntl();
  const { api, me, wishes } = useSession();
  const location = useLocation();
  const slots = SESSION_SLOTS;
  const routeState = location.state as SessionRouteState | null;
  const fromStart = routeState?.playbackSession;
  const [initial] = useState(() => (fromStart?.id === sessionId ? fromStart : listed && wishes.confirmed(listed)));
  const startNote = fromStart?.id === sessionId ? (routeState?.startNote ?? null) : null;

  const headingId = useId();
  const isPhone = useIsPhonePlayer();
  const [openSheet, setOpenSheet] = useState<'speakers' | 'queue' | null>(null);
  const sheet = isPhone ? openSheet : null;
  const { host: speakersHost, attach: attachSpeakers } = useMovableHost(undefined);
  const { host: stopHost, attach: attachStop } = useMovableHost(undefined);
  const { host: queueHost, attach: attachQueue } = useMovableHost(styles.queue);
  const [stopNotices, setStopNotices] = useState<HTMLElement | null>(null);
  const [libraryHost, setLibraryHost] = useState<HTMLElement | null>(null);

  const [endedBy, setEndedBy] = useState<EndedReason | null>(null);
  const [stopResult, setStopResult] = useState<StopResult | null>(null);
  const [announcement, setAnnouncement] = useState('');
  // Queue QU-5: this tab's Next at the last song was accepted; the end that follows is "finished".
  const [finishing, setFinishing] = useState(false);
  // Queue QU-6: the last file was over when the end was seen.
  const { byItself, note, markStopped, reasonNow } = useOwnEnd();
  // File controls E1: members that did not confirm, while the read is the one after the refusal.
  const [unconfirmed, setUnconfirmed] = useState<{ ids: readonly string[]; incarnation: number } | null>(null);

  const resource = useResource<PlaybackSession>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } }, signal }),
    );
    if (result.ok && !signal.aborted) {
      note(result.data);
    }
    return result;
  });
  const { state } = resource;
  const session = useWishedPlayback(state.status === 'ready' ? state.data : initial);

  // A first read that answers 404 is the full "Page not found" (PB-8, PB-18), unless the view
  // already rendered from the 201 of a start: then it is an end (PB-16).
  const firstReadGone =
    state.status === 'error' && isMissingError(state.error);
  const ended: EndedReason | null =
    endedBy ??
    (session?.lifecycle === 'ending'
      ? finishing
        ? 'finished'
        : session.endReason
          ? endedReasonOf(session.endReason, session.source)
          : byItself
            ? 'finished'
            : 'ended'
      : null);

  /** Ends the view in place (PB-16, N7), announced once (N3). */
  const end = (reason: EndedReason) => {
    if (ended) {
      return;
    }
    // Keeps the first reason, also against a late event that still holds an older render.
    setEndedBy((previous) => previous ?? (finishing ? 'finished' : reason));
    setAnnouncement(intl.formatMessage({ id: 'playback.session.hasEnded' }));
  };

  // Live updates (playback-sessions "Live updates"): this session, a member speaker, the origin
  // (room, speaker group), and `rights` (PB-17). The ended text follows what the read before the
  // end proved (PB-16, E18).
  const live = useLiveRead({
    resourceTypes: ['playbackSession', 'speaker', 'room', 'speakerGroup', 'rights'],
    match: (event) =>
      event.resourceType !== 'playbackSession' ||
      event.resourceId === undefined ||
      event.resourceId === sessionId,
    read: async () => {
      if (ended) {
        return { ok: true, status: 200, data: null };
      }
      const before = session;
      const result = await resource.refresh();
      if (result.ok && !result.superseded) {
        if (result.data.lifecycle === 'ending') {
          end(reasonNow(before, 'ending'));
        } else if (before?.sourceStatus === 'waiting' && result.data.sourceStatus === 'connected') {
          // SP-20: once, politely.
          setAnnouncement(intl.formatMessage({ id: 'playback.session.phoneConnected' }));
        }
      }
      return result;
    },
    onNotFound: () => end(reasonNow(session, 'not_found')),
  });

  // D-1: a first read that answers 404 after the start's 201 is an end like any other, announced.
  const goneAfterStart = firstReadGone && initial !== null;
  useEffect(() => {
    if (goneAfterStart) {
      // After the commit, as the reads here: the state change happens in the callback.
      void Promise.resolve().then(() => end('gone'));
    }
    // `end` only reads `ended`, which the effect's own state change settles.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [goneAfterStart]);
  // D-1: a first read that failed otherwise (network, 5xx) keeps the 201's data with an alert.
  const firstReadFailure =
    initial !== null && state.status === 'error' && !firstReadGone ? state.error : null;

  const isEnded = ended !== null;
  const origin = useOriginRead(session?.origin ?? null, isEnded);
  // PB-3: the name comes with the session (D-206); null only while nothing is loaded.
  const originName = session ? originNameOf(intl, session) : null;
  const skippedNames = useSkippedNames(session);

  // PB-16: the origin is read for Play again; focus lost with a removed control (Stop)
  // goes to the h1, and is never moved otherwise (N6).
  const refreshOrigin = origin.refresh;
  useEffect(() => {
    if (!isEnded) {
      return;
    }
    void refreshOrigin();
    const timer = window.setTimeout(() => {
      const active = document.activeElement;
      if (!active || active === document.body) {
        mainHeading()?.focus();
      }
    }, 0);
    return () => window.clearTimeout(timer);
  }, [isEnded, refreshOrigin]);

  const heading = sessionHeading(intl, originName);
  const missing = firstReadGone && !initial;
  usePageTitle(
    missing
      ? intl.formatMessage({ id: 'playback.session.titleNotFound' })
      : intl.formatMessage({ id: 'shell.title.format' }, { screen: heading }),
  );

  const running = session !== null && (session.lifecycle === 'starting' || session.lifecycle === 'active');
  const hasQueue = running && !ended && session.file !== undefined;
  // A sheet belongs to the phone and to its content: without them it is put away, not kept for later.
  if (openSheet !== null && (!isPhone || (openSheet === 'queue' && !hasQueue))) setOpenSheet(null);
  // On a computer the queue stands in the page's own pane beside the player.
  useEffect(
    () => (hasQueue && !isPhone ? attachQueue(queuePlace) : undefined),
    [hasQueue, isPhone, attachQueue, queuePlace],
  );

  const liveRegion = (
    <p className={vhStyles.visuallyHidden} aria-live="polite">
      {announcement}
    </p>
  );

  useEffect(() => {
    if (missing) onMissing(sessionId);
  }, [missing, onMissing, sessionId]);
  if (missing) {
    return null;
  }

  // Every state keeps the live region and the h1 at the same positions, so the h1 stays the same
  // element (and keeps the route focus, A7) from loading to the data and on to the ended state.
  const title = (
    <h1 id={headingId} className={styles.placeTitle} tabIndex={-1}>
      {session ? (
        <>
          <OriginSymbol origin={session.origin} name={session.originName} />
          {/* "Playback on" is said, not drawn: the symbol and the name are the place. */}
          <span>
            <FormattedMessage
              id="playback.session.headingOn"
              values={{
                name: originName,
                label: (chunks) => <span className={vhStyles.visuallyHidden}>{chunks}</span>,
                who: (chunks) => <span>{chunks}</span>,
              }}
            />
          </span>
        </>
      ) : (
        intl.formatMessage({ id: 'playback.session.heading' })
      )}
    </h1>
  );

  if (!session) {
    return (
      <div className={styles.view}>
        <div className={styles.player}>
          {liveRegion}
          {title}
          {state.status === 'error' ? (
            <ErrorAlert error={state.error} onRetry={resource.retry} fills />
          ) : (
            <SkeletonList
              statusText={intl.formatMessage({ id: 'playback.list.loading' })}
              slowMessage={intl.formatMessage({ id: 'playback.session.slowLoading' })}
              rows={2}
              onRetry={resource.retry}
            />
          )}
        </div>
      </div>
    );
  }

  if (ended) {
    const canPlayAgain = Boolean(origin.info?.use && origin.info.idle);
    return (
      <div className={styles.view}>
        <div className={styles.player} data-ended="">
          {liveRegion}
          {title}
          {/* The speakers are listed only when one of them did not stop. */}
          {stopResult?.members.some(({ result }) => result !== 'confirmed') && slots.stopResult ? (
            slots.stopResult({
              result: stopResult,
              originName,
              members: session.members,
              dismiss: () => setStopResult(null),
            })
          ) : (
            <p className={styles.over} role="status">
              {endedText(intl, ended)}
            </p>
          )}
          <div className={styles.links}>
            {canPlayAgain ? (
              <Link variant="primaryButton" href={playSheetPath(session.origin)}>
                {intl.formatMessage({ id: 'playback.session.playAgain' })}
              </Link>
            ) : null}
            <Link variant="button" href="/rooms">
              {intl.formatMessage({ id: 'playback.list.goRooms' })}
            </Link>
          </div>
        </div>
      </div>
    );
  }

  const speakersLabel = intl.formatMessage({ id: 'playback.session.members' });
  const queueLabel = intl.formatMessage({ id: 'playback.queue.heading' });
  const context: SessionSlotContext = {
    session,
    originName,
    headingId,
    isStarter: Boolean(me && session.startedBy && session.startedBy.id === me.id),
    refresh: () => void resource.refresh(),
    setSession: (data) => {
      note(data);
      resource.setData(data);
    },
    endAfterStop: (result) => {
      // The answer of this tab's Stop wins over an end the event stream showed a moment earlier:
      // the result and "Playback was stopped." belong together (PB-14, ST-3).
      setStopResult(result);
      setEndedBy('stopped');
      if (!ended) {
        setAnnouncement(intl.formatMessage({ id: 'playback.session.hasEnded' }));
      }
    },
    markGone: () => end(reasonNow(session, 'not_found')),
    markEnded: () => end(reasonNow(session, 'ending')),
    markFinishing: (endedNow) => {
      setFinishing(true);
      if (endedNow) {
        end('finished');
      }
    },
    markStopRefused: markStopped,
    markUnconfirmed: (ids, incarnation) => setUnconfirmed({ ids, incarnation }),
    announce: (text) => setAnnouncement((shown) => repeatable(shown, text)),
    isPhone,
    attachStop,
    keyStart: isPhone ? (
      <SheetKey
        icon={<SpeakerCabinet />}
        label={speakersLabel}
        isOpen={sheet === 'speakers'}
        onOpen={() => setOpenSheet('speakers')}
      />
    ) : undefined,
    keyEnd:
      isPhone && hasQueue ? (
        <SheetKey
          icon={<QueueLines />}
          label={queueLabel}
          isOpen={sheet === 'queue'}
          onOpen={() => setOpenSheet('queue')}
        />
      ) : undefined,
    isSpeakersShown: !isPhone || sheet === 'speakers',
    isQueueShown: isPhone ? sheet === 'queue' : queuePlace !== null,
    noticeHost: stopNotices,
    libraryHost,
  };
  const unconfirmedIds =
    unconfirmed !== null && unconfirmed.incarnation === session.incarnation ? unconfirmed.ids : [];
  // Without a master the one speaker's level is the volume of the playback, so its row has none.
  const [onlyMember] = session.members;
  const mainMember = session.masterVolume == null && session.members.length === 1 ? onlyMember : undefined;
  const volume = !running
    ? null
    : session.masterVolume != null
      ? slots.masterVolume?.(context)
      : mainMember
        ? slots.memberVolume?.(mainMember, context, true)
        : null;
  const closeSheet = () => setOpenSheet(null);

  return (
    <div className={styles.view}>
      <div className={styles.player}>
        {liveRegion}
        <div className={styles.placeRow}>
          {title}
          <SongKeys session={session} />
          {running && session.canControl ? <SleepKey session={session} setSession={context.setSession} /> : null}
        </div>
        {live.failure ? (
          <ErrorAlert error={live.failure} onRetry={live.retry} />
        ) : firstReadFailure ? (
          <ErrorAlert error={firstReadFailure} onRetry={resource.retry} />
        ) : null}
        {/* E13: the start had no answer and the sheet found the session afterwards (polite status). */}
        {startNote ? <Alert variant="info" title={startNote} /> : null}
        {/* C6 slot (PB-9, FR-APP-016, queue QU-1): the queue decides here, and only here, which part is
            drawn; cover and keys come from sessionCoverUrl and playbackAbilities. */}
        {hasQueue ? (
          slots.fileControls?.(context, slots.fileQueue, queueHost)
        ) : (
          <PlainPlayer context={context} pairing={slots.pairing?.(context)} announce={setAnnouncement} />
        )}
        {/* QU-6: after the last file was over nobody stopped it, so the notice is left out. */}
        {session.lifecycle === 'stopping' && !byItself ? (
          <p className={styles.stopping} role="status">
            {intl.formatMessage({ id: 'playback.session.stoppingWait' })}
          </p>
        ) : null}
        {createPortal(slots.stop?.(context, stopNotices), stopHost)}
        <div ref={setStopNotices} className={styles.stopNotices} />
        <div className={styles.volumeRow}>
          <div data-region="volume">{volume}</div>
        </div>
      </div>

      {createPortal(
        <SessionSpeakers
          context={context}
          reread={live.reread}
          skippedNames={skippedNames}
          unconfirmedIds={unconfirmedIds}
          levelOf={(member) => (running && member !== mainMember ? slots.memberVolume?.(member, context) : null)}
        >
          <p className={styles.foot}>
            <span>{startedLine(intl, session)}</span>
            {session.file ? (
              <span ref={setLibraryHost} />
            ) : (
              <span>{sourceKindLabel(intl, session.source.kind)}</span>
            )}
          </p>
        </SessionSpeakers>,
        speakersHost,
      )}
      {isPhone ? null : <div ref={attachSpeakers} className={styles.speakersPlace} />}
      {isPhone ? (
        <>
          <PlayerSheet
            isOpen={sheet === 'speakers'}
            label={speakersLabel}
            light={light}
            announcement={announcement}
            onClose={closeSheet}
          >
            <div ref={attachSpeakers} className={styles.sheetPlace} />
          </PlayerSheet>
          <PlayerSheet
            isOpen={sheet === 'queue'}
            label={queueLabel}
            light={light}
            announcement={announcement}
            onClose={closeSheet}
          >
            <div ref={attachQueue} className={styles.sheetPlace} data-fills="" />
          </PlayerSheet>
        </>
      ) : null}
    </div>
  );
}
