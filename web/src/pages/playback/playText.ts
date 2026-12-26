import type { PlaybackSummary, Speaker, TargetKind } from '../../api';
import type { IntlShape } from 'react-intl';
import type { MessageId } from '../../i18n';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';

/** The item a Play control or play sheet is about (start-playback SP-1 to SP-5). */
export interface PlayTarget {
  readonly kind: TargetKind;
  readonly id: string;
  readonly name: string;
}

/** The item data the Play control follows as a hint (SP-2); the server decides at Start (SP-11). */
export interface PlayControlInput {
  readonly target: PlayTarget;
  readonly use: boolean;
  readonly playback: PlaybackSummary;
  /** Individual speakers: the `online` flag. */
  readonly online?: boolean;
  /** Rooms and speaker groups: `members` as returned. */
  readonly members?: readonly { readonly online: boolean }[];
  /** Name of the playback origin when the screen holds it ("Playing as part of Patio."). */
  readonly originName?: string;
}

export type PlayControlState =
  /** No `rights.use`: no control at all (hidden, not disabled; FR-APP-003). */
  | { readonly kind: 'hidden' }
  /** The item is the origin of a starting or playing session: Stop (OriginStop) in place of Play. */
  | { readonly kind: 'origin'; readonly sessionId: string | null }
  /**
   * Active in a session whose origin is another target: Play disabled with the reason and the
   * session link. A speaker directory row shows Open playback instead (SP-2).
   */
  | { readonly kind: 'member'; readonly reason: string; readonly sessionId: string | null }
  /** Play, enabled without a reason, else disabled with the reason as text. */
  | {
      readonly kind: 'play';
      readonly reason: string | null;
      /** "Open playback" next to the reason, for a visible session of another origin. */
      readonly sessionId: string | null;
      /** The reason is that the speaker itself is offline (the header shows the offline icon). */
      readonly offline?: true;
    };

const ACTIVE: readonly PlaybackSummary['state'][] = ['starting', 'playing'];

function isOrigin(target: PlayTarget, playback: PlaybackSummary): boolean {
  return playback.origin?.kind === target.kind && playback.origin.id === target.id;
}

/** "Patio has no speakers yet." / "This speaker group has no speakers." (SP-2, E5, Q11). */
export function noMembersText(intl: IntlShape, target: PlayTarget): string {
  return target.kind === 'speakerGroup'
    ? intl.formatMessage({ id: 'playback.play.groupEmpty' })
    : intl.formatMessage({ id: 'playback.play.noMembersYet' }, { name: target.name });
}

/** The state reason that blocks a start (SP-2, SP-8), from `online` or `members`; null when none. */
export function stateReason(
  intl: IntlShape,
  target: PlayTarget,
  online: boolean | undefined,
  members: readonly { readonly online: boolean }[] | undefined,
): string | null {
  if (target.kind === 'speaker') {
    return online === false ? intl.formatMessage({ id: 'playback.play.offline' }, { name: target.name }) : null;
  }
  if (!members || members.length === 0) {
    return noMembersText(intl, target);
  }
  if (!members.some((member) => member.online)) {
    return intl.formatMessage({ id: 'playback.play.noneOnline' }, { name: target.name });
  }
  return null;
}

/** What the Play control of a row or detail header shows (start-playback SP-2, play-entry.html). */
export function playControlState(intl: IntlShape, input: PlayControlInput): PlayControlState {
  const { target, playback } = input;
  if (!input.use) {
    return { kind: 'hidden' };
  }
  if (ACTIVE.includes(playback.state)) {
    if (isOrigin(target, playback)) {
      return { kind: 'origin', sessionId: playback.sessionId ?? null };
    }
    return {
      kind: 'member',
      reason: input.originName
        ? intl.formatMessage({ id: 'playback.play.partOf' }, { name: input.originName })
        : intl.formatMessage({ id: 'playback.play.inAnotherSession' }),
      sessionId: playback.sessionId ?? null,
    };
  }
  if (playback.state === 'busy') {
    // The origin is hidden (FR-PLAY-007 Hidden origin): no session details, no link.
    return { kind: 'play', reason: intl.formatMessage({ id: 'playback.play.inUse' }), sessionId: null };
  }
  const reason = stateReason(intl, target, input.online, input.members);
  return {
    kind: 'play',
    reason,
    sessionId: null,
    ...(reason !== null && target.kind === 'speaker' ? { offline: true as const } : {}),
  };
}

/**
 * The origin name a speaker screen holds: its own room when the speaker plays as part of that
 * room's session (SP-2 "Playing as part of Patio."). Undefined otherwise ("Playing in another
 * session.").
 */
export function speakerOriginName(speaker: Speaker): string | undefined {
  const origin = speaker.playback.origin;
  const room = speaker.roomAssignment;
  if (origin?.kind === 'room' && room.state === 'assigned' && room.room.id === origin.id) {
    return room.room.name;
  }
  return undefined;
}

/** An inline alert of the play sheet (SP-14): title, optional body and an optional link. */
export interface StartAlert {
  /** Danger unless set; E13's "Playback did not start." is an info alert. */
  readonly variant?: 'danger' | 'info';
  readonly title: string;
  readonly body?: string;
  readonly link?: { readonly label: string; readonly href: string };
  /** node_refused and node_timeout: one explicit Retry that sends the same request (Q3). */
  readonly retry?: boolean;
  /** audio_engine_unavailable: Retry stays off for this many seconds (the server's Retry-After). */
  readonly retryAfterSeconds?: number;
  /** 404 not_found: the target is gone or hidden (E9); the alert replaces Start. */
  readonly gone?: boolean;
}

export interface StartErrorContext {
  readonly target: PlayTarget;
  /** Speaker names the sheet holds, by ID (the target and its members). */
  readonly names: ReadonlyMap<string, string>;
  /** Manage on the speaker group, for the "Add speakers to the group." link of E5. */
  readonly canManage: boolean;
}

function busyNames(error: NormalizedApiError, context: StartErrorContext): string[] | null {
  const ids = error.details.speakerIds ?? [];
  const names = ids.map((id) => context.names.get(id));
  if (names.length === 0 || names.some((name) => name === undefined)) {
    return null;
  }
  return names as string[];
}

/**
 * E4 `speaker_busy`: names the busy speakers (or the 5.3 text when one cannot be named) and says
 * nothing started; "Open that playback" only with a session ID, else what to do instead. E13 uses
 * it without a session ID when the target turned out busy.
 */
export function speakerBusyAlert(
  intl: IntlShape,
  target: PlayTarget,
  names: readonly string[] | null,
  sessionId: string | null,
): StartAlert {
  const action = sessionId
    ? { link: { label: intl.formatMessage({ id: 'playback.start.openThat' }), href: `/playback/${sessionId}` } }
    : { body: intl.formatMessage({ id: 'playback.start.stopFirst' }) };
  if (!names || names.length === 0) {
    return { title: intl.formatMessage({ id: 'playback.start.busyUnnamed' }), ...action };
  }
  const values = { names: intl.formatList(names, { type: 'conjunction' }), count: names.length, target: target.name };
  return {
    title: intl.formatMessage(
      { id: target.kind === 'speaker' ? 'playback.start.busy' : 'playback.start.busyOn' },
      values,
    ),
    ...action,
  };
}

/** E13: the server answered again and the target is still idle. */
export function startDidNotHappen(intl: IntlShape): StartAlert {
  return { variant: 'info', title: intl.formatMessage({ id: 'playback.start.didNotHappen' }) };
}

/** The alert of a refused or failed `startPlayback` (start-playback E1 to E13). */
export function startErrorAlert(
  intl: IntlShape,
  error: NormalizedApiError,
  context: StartErrorContext,
): StartAlert {
  const { target } = context;
  const t = (id: MessageId, values?: Record<string, string | number>) =>
    intl.formatMessage({ id }, values);
  switch (error.code) {
    case 'not_found':
      return { title: t('playback.start.notFound'), gone: true };
    case 'speaker_busy':
      return speakerBusyAlert(intl, target, busyNames(error, context), error.details.sessionId ?? null);
    case 'speaker_offline': {
      const name =
        target.kind === 'speaker' ? target.name : (busyNames(error, context)?.[0] ?? t('playback.start.theSpeaker'));
      return { title: t('playback.start.speakerOffline', { name }), body: t('playback.start.speakerOfflineBody') };
    }
    case 'no_online_member':
      if (target.kind === 'room' && context.names.size === 0) {
        return { title: noMembersText(intl, target) };
      }
      return {
        title: t('playback.start.noneOnline', { name: target.name }),
        body: t('playback.start.noneOnlineBody'),
      };
    case 'group_empty':
      return {
        title: t('playback.play.groupEmpty'),
        ...(context.canManage
          ? { link: { label: t('playback.start.addSpeakers'), href: `/speaker-groups/${target.id}` } }
          : {}),
      };
    case 'node_refused': {
      const names = busyNames(error, context);
      return names
        ? {
            title: t('playback.start.refused', { names: intl.formatList(names, { type: 'conjunction' }), count: names.length }),
            body: t('playback.start.refusedBody'),
            retry: true,
          }
        : { title: t('playback.start.refusedUnnamed'), retry: true };
    }
    case 'node_timeout': {
      const names = busyNames(error, context);
      return names
        ? {
            title: t('playback.start.timeout', { names: intl.formatList(names, { type: 'conjunction' }), count: names.length }),
            body: t('playback.start.timeoutBody'),
            retry: true,
          }
        : { title: t('playback.start.timeoutUnnamed'), retry: true };
    }
    case 'audio_engine_unavailable': {
      const texts = apiErrorTexts(intl, error);
      return {
        title: texts.message,
        ...(texts.recovery ? { body: texts.recovery } : {}),
        retry: true,
        retryAfterSeconds: error.details.retryAfterSeconds ?? 1,
      };
    }
    case 'source_unsupported':
      return { title: t('playback.start.sourceUnsupported'), body: t('playback.start.sourceUnsupportedBody') };
    case 'forbidden':
      return { title: t('playback.start.forbidden'), body: t('playback.start.forbiddenBody') };
    default:
      if (error.kind === 'network') {
        return { title: t('playback.start.network'), body: t('playback.start.networkBody') };
      }
      {
        const texts = apiErrorTexts(intl, error);
        return { title: texts.message, ...(texts.recovery ? { body: texts.recovery } : {}) };
      }
  }
}
