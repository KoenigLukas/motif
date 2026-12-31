import type { IntlShape } from 'react-intl';
import { callApi, type MemberStopResult, type MotifApiClient, type PlaybackSession, type TargetKind } from '../../api';
import type { ToastInput } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { joinNames } from './format';

export interface PlaceTarget {
  readonly kind: TargetKind;
  readonly id: string;
}

/** Adds a place to a playback. `taken`: the playbacks the user agreed to take speakers from; null: none. */
export const addPlace = (api: MotifApiClient, sessionId: string, { kind, id }: PlaceTarget, taken: readonly string[] | null) =>
  callApi(() =>
    api.client.POST('/playback/sessions/{sessionId}/targets', {
      params: { path: { sessionId } },
      body: { target: { kind, id }, takeOver: taken !== null, ...(taken ? { takeOverSessionIds: [...taken] } : {}) },
    }),
  );

/** Takes a place out of a playback. */
export const removePlace = (api: MotifApiClient, sessionId: string, { kind, id }: PlaceTarget) =>
  callApi(() =>
    api.client.POST('/playback/sessions/{sessionId}/targets/remove', {
      params: { path: { sessionId } },
      body: { target: { kind, id } },
    }),
  );

/** The playbacks that hold speakers of the place, when that is why it was refused; null: another refusal. */
export const busyWith = (error: NormalizedApiError): readonly string[] | null =>
  error.kind === 'catalogue' && error.code === 'speaker_busy' ? (error.details.sessionIds ?? []) : null;

/** The speakers taken out that did not say they stopped. */
export const unreleasedOf = (members: readonly MemberStopResult[]) => members.filter(({ result }) => result !== 'confirmed');

/** Names the speakers that may still play for a moment. `session`: the playback while it still had them. */
export function unreleasedToast(intl: IntlShape, session: PlaybackSession, members: readonly MemberStopResult[]): ToastInput {
  const names = members.map(
    ({ speakerId }) => session.members.find(({ speaker }) => speaker.id === speakerId)?.speaker.name ?? intl.formatMessage({ id: 'playback.file.aSpeaker' }),
  );
  return { variant: 'warning', title: intl.formatMessage({ id: 'shell.stop.unconfirmed' }, { names: joinNames(intl, names), count: names.length }) };
}
