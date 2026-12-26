import { callApi, callWithApi, type ApiResult, type components, type MotifApiClient } from '../../api';
import type { MembersChange } from '../shared/membersText';

/** `changeSpeakerGroupMembers` with only the member lists of the change; the answer is the whole group. */
export function saveSpeakerGroupMembers(
  api: MotifApiClient | null,
  speakerGroupId: string,
  change: MembersChange,
): Promise<ApiResult<components['schemas']['SpeakerGroup']>> {
  return callWithApi(api, (client) =>
    callApi(() =>
      client.client.PATCH('/speaker-groups/{speakerGroupId}', {
        params: { path: { speakerGroupId } },
        body: {
          ...(change.addSpeakerIds ? { addSpeakerIds: [...change.addSpeakerIds] } : {}),
          ...(change.removeSpeakerIds ? { removeSpeakerIds: [...change.removeSpeakerIds] } : {}),
        },
      }),
    ),
  );
}
