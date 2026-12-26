import { callApi, callWithApi, type ApiResult, type components, type MotifApiClient } from '../../api';
import type { MembersChange } from '../shared/membersText';

/** `changeRoomMembers` with only the member lists of the change; the answer is the whole room. */
export function saveRoomMembers(
  api: MotifApiClient | null,
  roomId: string,
  change: MembersChange,
): Promise<ApiResult<components['schemas']['Room']>> {
  return callWithApi(api, (client) =>
    callApi(() =>
      client.client.POST('/rooms/{roomId}/members', {
        params: { path: { roomId } },
        body: {
          ...(change.addSpeakerIds ? { addSpeakerIds: [...change.addSpeakerIds] } : {}),
          ...(change.removeSpeakerIds ? { removeSpeakerIds: [...change.removeSpeakerIds] } : {}),
        },
      }),
    ),
  );
}
