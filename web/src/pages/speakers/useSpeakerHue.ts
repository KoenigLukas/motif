import type { Speaker } from '../../api';
import { usePlaceHue } from '../../theme';

/** The colour of a drawn speaker (ADR 0142): that of the room it stands in, its own without a visible one. */
export function useSpeakerHue(speaker: Pick<Speaker, 'id' | 'roomAssignment'> | null): number | null {
  const assignment = speaker?.roomAssignment;
  return usePlaceHue(assignment?.state === 'assigned' ? assignment.room.id : speaker?.id);
}
