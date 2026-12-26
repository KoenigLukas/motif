import type { IntlShape } from 'react-intl';
import type { PlaybackSummary, Room, Speaker } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { apiErrorTexts, catalogueRecovery } from '../../errors';
import { errorTextFor } from './errorText';

/** The two variants of the members section (CD4 "Members (shared by rooms and speaker groups)"). */
export type MembersVariant = 'room' | 'speakerGroup';

export interface MembersChange {
  readonly addSpeakerIds?: readonly string[];
  readonly removeSpeakerIds?: readonly string[];
}

/** True when a session that targets this room or speaker group is starting or running (MB-5). */
export function isTargetPlaying(
  variant: MembersVariant,
  itemId: string,
  playback: PlaybackSummary,
): boolean {
  const origin = playback.origin;
  return (
    (playback.state === 'starting' || playback.state === 'playing') &&
    origin !== undefined &&
    origin !== null &&
    origin.kind === variant &&
    origin.id === itemId
  );
}

/** "Speakers can't change while Patio is playing." (E6, MB-5). */
export function playingReason(intl: IntlShape, itemName: string): string {
  return intl.formatMessage({ id: 'components.members.playingReason' }, { name: itemName });
}

export interface MemberFailureText {
  readonly title: string;
  readonly body?: string;
  readonly details?: string;
}

/** The refusal texts of E3, E4, E6, E7 and E8 for a member change (the screen names the item). */
export function memberFailureText(
  intl: IntlShape,
  error: NormalizedApiError,
  itemName: string,
): MemberFailureText {
  const details = apiDetails(intl, error);
  if (error.kind !== 'network') {
    if (error.code === 'target_playing') {
      return {
        title: playingReason(intl, itemName),
        body: intl.formatMessage({ id: 'components.members.stopFirst' }),
        details,
      };
    }
    if (error.code === 'forbidden') {
      return {
        title: intl.formatMessage({ id: 'components.members.forbiddenTitle' }),
        body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        details,
      };
    }
    if (error.code === 'validation_failed' || error.code === 'not_found') {
      return { title: intl.formatMessage({ id: 'components.members.unavailable' }), details };
    }
  }
  return { title: errorTextFor(intl, error), details };
}

function apiDetails(intl: IntlShape, error: NormalizedApiError): string | undefined {
  return apiErrorTexts(intl, error).detailsText ?? undefined;
}

/** What the picker offers for one open dialog (MB-3). */
export interface OfferedSpeaker {
  readonly speaker: Speaker;
  /** Name of the room the speaker leaves, when adding moves it (room variant only). */
  readonly fromRoom?: string;
  /** Set when the previous room itself plays: the row is disabled with this reason. */
  readonly disabledReason?: string;
}

/**
 * Who the picker offers (MB-3): speakers with `rights.manage` that are not members yet. Room
 * variant: a speaker in a room is offered only when that room has `rights.manage` (read from
 * `listRooms`); a hidden assignment is never offered; a source room that plays disables the row.
 */
export function offeredSpeakers(
  intl: IntlShape,
  variant: MembersVariant,
  itemId: string,
  memberIds: ReadonlySet<string>,
  speakers: readonly Speaker[],
  rooms: readonly Room[],
): OfferedSpeaker[] {
  const offered: OfferedSpeaker[] = [];
  for (const speaker of speakers) {
    if (!speaker.rights.manage || memberIds.has(speaker.id)) {
      continue;
    }
    if (variant === 'speakerGroup') {
      offered.push({ speaker });
      continue;
    }
    const assignment = speaker.roomAssignment;
    if (assignment.state === 'none') {
      offered.push({ speaker });
    } else if (assignment.state === 'assigned' && assignment.room.id !== itemId) {
      const from = rooms.find((room) => room.id === assignment.room.id);
      if (!from?.rights.manage) {
        continue;
      }
      offered.push({
        speaker,
        fromRoom: assignment.room.name,
        disabledReason: isTargetPlaying('room', from.id, from.playback)
          ? intl.formatMessage(
              { id: 'components.members.roomPlaying' },
              { room: assignment.room.name },
            )
          : undefined,
      });
    }
  }
  return offered;
}

/** The success toast after Add speakers: one move, one add or several (MB-4). */
export function addedToastTitle(
  intl: IntlShape,
  added: readonly { name: string; fromRoom?: string }[],
  itemName: string,
): string {
  const moved = added.length === 1 ? added[0]?.fromRoom : undefined;
  if (added.length === 1 && moved !== undefined) {
    return intl.formatMessage(
      { id: 'components.members.movedToast' },
      { speaker: added[0]?.name, from: moved, item: itemName },
    );
  }
  return added.length === 1
    ? intl.formatMessage({ id: 'components.members.addedToast' }, { speaker: added[0]?.name, item: itemName })
    : intl.formatMessage({ id: 'components.members.addedManyToast' }, { count: added.length, item: itemName });
}
