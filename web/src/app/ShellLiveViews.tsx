import { useEffect, useRef } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useLocation } from 'react-router';
import type { PlaybackSession, SessionMember } from '../api';
import { useToast, type ToastInput } from '../components';
import type { ResourceEvent } from '../live';
import { useOriginNames } from '../pages/playback/originNames';
import { playingAddress, useChosenPlayback } from '../pages/playback/player/ChosenPlayback';
import { useSession } from '../session/SessionContext';

function isMemberOnline(member: SessionMember): boolean {
  return member.speaker.online && member.status !== 'offline';
}

/** Whether a playbackSession list holds the event's speaker, room or group as origin or member. */
export function sessionsShowResource(
  sessions: readonly PlaybackSession[],
  event: ResourceEvent,
): boolean {
  const id = event.resourceId;
  switch (event.resourceType) {
    case 'playbackSession':
    case 'rights':
      return true;
    case 'speaker':
      return sessions.some(
        (session) =>
          (session.origin.kind === 'speaker' && session.origin.id === id) ||
          session.members.some((member) => member.speaker.id === id),
      );
    case 'room':
    case 'speakerGroup':
      return sessions.some(
        (session) => session.origin.kind === event.resourceType && session.origin.id === id,
      );
    case 'queue':
      return sessions.some((session) => session.id === id);
    default:
      return false;
  }
}

export interface BackgroundToastContext {
  /** The current route; no toast for an item whose own screen is shown (N4). */
  readonly pathname: string;
  readonly intl: IntlShape;
  readonly isStoppedByThisTab: (sessionId: string) => boolean;
  /** The playback chosen when the list was read: Playing shows it when its address names none. */
  readonly chosenId?: string | undefined;
  /** The origin name of PB-3 (null while its read is pending); default: none. */
  readonly originName?: (session: PlaybackSession) => string | null;
}

/**
 * The N4 toasts for one re-read of the playback bar: (a) a member of a shown session went
 * offline (a persistent warning), (b) a shown session ended that this tab did not stop (an info
 * toast that dismisses itself, FEAT-089), merged per kind within one second by the toast provider.
 */
export function backgroundToastsFor(
  before: readonly PlaybackSession[],
  after: readonly PlaybackSession[],
  context: BackgroundToastContext,
): ToastInput[] {
  const toasts: ToastInput[] = [];
  const offlineSpeakers = new Set<string>();
  // Playing says itself how the playback it shows ended (FEAT-162).
  const playing = playingAddress(context.pathname);
  const shownId = playing === null ? undefined : (playing.sessionId ?? context.chosenId);
  for (const previous of before) {
    const next = after.find((session) => session.id === previous.id);
    if (next === undefined) {
      if (
        !context.isStoppedByThisTab(previous.id) &&
        previous.id !== shownId
      ) {
        // PB-3: the origin's own name, never a member name; none while its read is pending.
        const originName = context.originName?.(previous) ?? null;
        // FEAT-089: an end is news, not a problem: an info toast that dismisses itself.
        toasts.push({
          variant: 'info',
          persistent: false,
          title: originName
            ? context.intl.formatMessage({ id: 'shell.toast.sessionEndedNamed' }, { name: originName })
            : context.intl.formatMessage({ id: 'shell.toast.sessionEnded' }),
          mergeKey: 'live-session-ended',
          mergeTitle: (count) =>
            context.intl.formatMessage({ id: 'shell.toast.sessionsEnded' }, { count }),
        });
      }
      continue;
    }
    for (const member of previous.members) {
      const speakerId = member.speaker.id;
      const now = next.members.find((candidate) => candidate.speaker.id === speakerId);
      if (
        now === undefined ||
        !isMemberOnline(member) ||
        isMemberOnline(now) ||
        offlineSpeakers.has(speakerId) ||
        context.pathname === `/speakers/${speakerId}` ||
        context.pathname.startsWith(`/speakers/${speakerId}/`)
      ) {
        continue;
      }
      offlineSpeakers.add(speakerId);
      toasts.push({
        variant: 'warning',
        persistent: true,
        title: context.intl.formatMessage({ id: 'shell.toast.speakerOffline' }, { name: now.speaker.name }),
        mergeKey: 'live-speaker-offline',
        mergeTitle: (count) => context.intl.formatMessage({ id: 'shell.toast.speakersOffline' }, { count }),
      });
    }
  }
  return toasts;
}

/**
 * Registers the shell's live re-reads with the scheduler while the shell is shown (CD2
 * live-updates.md section 6, "Shell" column): getMe, listPlaybackSessions and, for
 * administrators, listPendingSpeakers, one view each. `resync` and the reload after a
 * reconnect reach every registered view through the scheduler. Pages reuse the held `me`,
 * `sessions` and `pendingCount` of useSession() instead of registering these reads again.
 */
export function ShellLiveViews() {
  const { me, sessions, shellReads, isStoppedByThisTab, liveConnection, liveScheduler } =
    useSession();
  const registry = liveScheduler;
  const { addToast } = useToast();
  const intl = useIntl();
  const location = useLocation();
  const isAdmin = me?.isAdmin === true;

  const originName = useOriginNames(sessions);
  const chosenId = useChosenPlayback().chosen?.id;
  const latest = useRef({
    me,
    sessions,
    pathname: location.pathname,
    addToast,
    intl,
    isStoppedByThisTab,
    originName,
    chosenId,
  });
  useEffect(() => {
    latest.current = {
      me,
      sessions,
      pathname: location.pathname,
      addToast,
      intl,
      isStoppedByThisTab,
      originName,
      chosenId,
    };
  });

  // Section 4: no toasts for changes made while the tab was hidden. Any hidden period counts,
  // with or without an event in it: the reloads after it (Refused re-read on visible, reconnect
  // after the watchdog or a drop, bfcache pageshow) carry changes the user did not watch. The
  // flag is cleared by the next bar read, which takes its result as the new baseline.
  const hiddenSinceLastReadRef = useRef(document.visibilityState === 'hidden');
  useEffect(() => {
    const markHidden = (): void => {
      if (document.visibilityState === 'hidden') {
        hiddenSinceLastReadRef.current = true;
      }
    };
    const onPageHide = (): void => {
      hiddenSinceLastReadRef.current = true;
    };
    document.addEventListener('visibilitychange', markHidden);
    window.addEventListener('pagehide', onPageHide);
    return () => {
      document.removeEventListener('visibilitychange', markHidden);
      window.removeEventListener('pagehide', onPageHide);
    };
  }, []);

  useEffect(() => {
    if (registry === null) {
      return undefined;
    }
    const handle = registry.register({
      name: 'shell:getMe',
      resourceTypes: ['user', 'userGroup', 'rights'],
      match: (event) => {
        const current = latest.current.me;
        if (event.resourceType === 'user') {
          return current !== null && event.resourceId === current.id;
        }
        if (event.resourceType === 'userGroup') {
          // Me.userGroups is present for administrators only; without it every group matches.
          const groups = current?.userGroups;
          return groups === undefined || groups.some((group) => group.id === event.resourceId);
        }
        return true;
      },
      read: () => shellReads.me(),
    });
    return () => handle.unregister();
  }, [registry, shellReads]);

  useEffect(() => {
    if (registry === null) {
      return undefined;
    }
    const handle = registry.register({
      name: 'shell:listPlaybackSessions',
      resourceTypes: ['playbackSession', 'speaker', 'room', 'speakerGroup', 'queue', 'rights'],
      match: (event) => sessionsShowResource(latest.current.sessions, event),
      read: async () => {
        const { sessions: before, chosenId: shownBefore } = latest.current;
        const sawHidden = hiddenSinceLastReadRef.current;
        hiddenSinceLastReadRef.current = document.visibilityState === 'hidden';
        const result = await shellReads.sessions();
        if (
          typeof result !== 'boolean' &&
          result.ok &&
          !sawHidden &&
          document.visibilityState !== 'hidden'
        ) {
          const {
            pathname,
            addToast: add,
            intl: currentIntl,
            isStoppedByThisTab: stopped,
            originName: nameOf,
          } = latest.current;
          for (const toast of backgroundToastsFor(before, result.data.items, {
            pathname,
            intl: currentIntl,
            isStoppedByThisTab: stopped,
            originName: nameOf,
            chosenId: shownBefore,
          })) {
            add(toast);
          }
        }
        return result;
      },
      onFailure: () => shellReads.showSessionsFailure(),
    });
    return () => handle.unregister();
  }, [registry, shellReads]);

  useEffect(() => {
    if (registry === null || !isAdmin) {
      return undefined;
    }
    const handle = registry.register({
      name: 'shell:listPendingSpeakers',
      resourceTypes: ['pendingSpeaker', 'rights'],
      read: () => shellReads.pendingSpeakers(),
      onFailure: () => shellReads.showPendingSpeakersFailure(),
    });
    return () => handle.unregister();
  }, [registry, shellReads, isAdmin]);

  // LU-2: the stream can open before the shell has rendered (getMe resolves, start() runs, the
  // headers arrive before React commits), so the scheduler's reload on open found no views.
  // The shell's reads started before that open are repeated once here.
  useEffect(() => {
    if (registry !== null && liveConnection?.getStatus().state === 'open') {
      registry.reloadAll();
    }
    // Only when the shell is first shown; later opens reload through onOpened.
  }, [registry, liveConnection]);

  return null;
}
