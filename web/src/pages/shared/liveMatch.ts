import type { ResourceEvent } from '../../live';
import type { UserRights } from '../../api';

/** True when the event's item is listed in `effective`, or is a user group that grants something in it. */
export function listedInEffective(rights: UserRights | null, event: ResourceEvent): boolean {
  if (rights === null || event.resourceId === undefined) {
    return true;
  }
  const id = event.resourceId;
  const { speakers, rooms, speakerGroups } = rights.effective;
  switch (event.resourceType) {
    case 'speaker':
      return speakers.some((item) => item.itemId === id);
    case 'room':
      return rooms.some((item) => item.itemId === id);
    case 'speakerGroup':
      return speakerGroups.some((item) => item.itemId === id);
    case 'userGroup':
      return [...speakers, ...rooms, ...speakerGroups].some((item) =>
        item.via.some((via) => via.source === 'userGroup' && via.id === id),
      );
    default:
      return false;
  }
}
