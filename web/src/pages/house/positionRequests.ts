/** The requests that store where a speaker stands on its room's plan, and what a refused one says. */
import type { IntlShape } from 'react-intl';
import { callApi } from '../../api';
import { apiErrorTexts, catalogueMessage, catalogueRecovery, type NormalizedApiError } from '../../errors';
import type { useSession } from '../../session/SessionContext';
import { isInside, type PlanPoint, type PlanSize } from './planGeometry';
import { sizeSentence } from './planUnits';

export type Api = NonNullable<ReturnType<typeof useSession>['api']>;

/** setRoomSpeakerPosition (D-206). */
export const putPosition = (api: Api, roomId: string, speakerId: string, { x, y }: PlanPoint) =>
  callApi(() => api.client.PUT('/rooms/{roomId}/plan/positions/{speakerId}', { params: { path: { roomId, speakerId } }, body: { x, y } }));

/** clearRoomSpeakerPosition. */
export const deletePosition = (api: Api, roomId: string, speakerId: string) =>
  callApi(() => api.client.DELETE('/rooms/{roomId}/plan/positions/{speakerId}', { params: { path: { roomId, speakerId } } }));

/** What a refused or failed change of a position says, and what it re-reads first. */
export async function positionFailure(intl: IntlShape, error: NormalizedApiError, { name, roomName, point, readAgain, onForbidden }: {
  readonly name: string;
  readonly roomName: string;
  /** The point that was sent. */
  readonly point: PlanPoint;
  /** Reads the room and its plan anew. */
  readonly readAgain: () => Promise<
    | { readonly ok: true; readonly data: { readonly room: { readonly name: string }; readonly plan: PlanSize | null; readonly planError: unknown } }
    | { readonly ok: false }
  >;
  /** The rights are gone: what decides who may move what is read again. */
  readonly onForbidden: () => void;
}) {
  let reason: string;
  let recovery: string | undefined;
  let blocked = false;
  const final = error.code === 'not_found' || error.code === 'speaker_not_in_room';
  if (error.code === 'forbidden') {
    // The rights are read again; the controls that are no longer allowed disappear (RP-6).
    reason = intl.formatMessage({ id: 'rooms.plan.placing.forbidden' }, { speakerName: name, roomName });
    recovery = catalogueRecovery(intl, 'forbidden') ?? undefined;
    blocked = true;
    void readAgain();
    onForbidden();
  } else if (error.code === 'not_found') {
    const again = await readAgain();
    const gone = again.ok && again.data.plan === null && again.data.planError === null;
    reason = gone
      ? intl.formatMessage({ id: 'rooms.plan.deletedElsewhere' }, { name: again.ok ? again.data.room.name : roomName })
      : catalogueMessage(intl, 'not_found');
    recovery = gone ? undefined : intl.formatMessage({ id: 'rooms.plan.placing.reloadPlan' });
  } else if (error.code === 'speaker_not_in_room') {
    void readAgain();
    const texts = apiErrorTexts(intl, error);
    reason = texts.message;
    recovery = texts.recovery ?? undefined;
  } else if (error.code === 'validation_failed') {
    // The plan may have been resized: the text follows what the re-read shows.
    const again = await readAgain();
    const plan = again.ok ? again.data.plan : null;
    reason =
      plan && !isInside(point, plan)
        ? intl.formatMessage({ id: 'rooms.plan.placing.outside' }, { size: sizeSentence(intl, plan.width, plan.height) })
        : catalogueMessage(intl, 'invalid_request');
  } else {
    const texts = apiErrorTexts(intl, error);
    reason = texts.message;
    recovery = error.kind === 'network' ? undefined : (texts.recovery ?? undefined);
    void readAgain();
  }
  return { name, reason, recovery, blocked, final, details: apiErrorTexts(intl, error).detailsText ?? undefined };
}
