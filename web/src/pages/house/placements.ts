/** What is sent to put a speaker somewhere on its room's plan (D-289), and what an undo has to see first. */
import { callApi, type Room, type RoomPlan } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { clampToPlan } from './planGeometry';
import { deletePosition, putPosition, type Api } from './positionRequests';
import { isSamePoint, pointOnPlan, type Placement, type PlanSpot } from './steps';


export type StoredPlacement =
  /** It is there now. */
  | { readonly kind: 'placed'; readonly point: PlanSpot | null }
  /** Nothing to do: it is there already. */
  | { readonly kind: 'same' }
  /** An undo: the speaker is not where this user left it. */
  | { readonly kind: 'changed' }
  | { readonly kind: 'left' }
  /** The room has no size, and this user may not give it one. */
  | { readonly kind: 'noSize' }
  | { readonly kind: 'failed'; readonly error: NormalizedApiError; readonly point: PlanSpot };

export interface PlacementDeps {
  readonly api: Api;
  readonly rooms: () => readonly Room[];
  readonly plan: (roomId: string) => RoomPlan | undefined;
  /** Takes a plan that was read or written; null: the room has none. */
  readonly holdPlan: (roomId: string, plan: RoomPlan | null) => void;
}

export const readPlan = (api: Api, roomId: string) =>
  callApi(() => api.client.GET('/rooms/{roomId}/plan', { params: { path: { roomId } } }));

/**
 * Stores a placement. With `expected` it takes a change back: only while the speaker is still where that change left it
 * (`undefined` inside: the answer was lost, so it may be where the change wanted it).
 */
export async function storePlacement({ api, rooms, plan: heldPlan, holdPlan }: PlacementDeps, change: Placement, expected?: { readonly point: PlanSpot | null | undefined }): Promise<StoredPlacement> {
  const { roomId, speakerId, from } = change;
  const failed = (error: NormalizedApiError): StoredPlacement => ({ kind: 'failed', error, point: change.to ?? from ?? { x: 0, y: 0 } });
  const room = rooms().find(({ id }) => id === roomId);
  let plan = expected ? undefined : heldPlan(roomId);
  if (expected) {
    if (!room || !room.members.some(({ id }) => id === speakerId)) return { kind: 'left' };
    const read = await readPlan(api, roomId);
    if (!read.ok) return read.error.code === 'not_found' ? { kind: 'changed' } : failed(read.error);
    plan = read.data;
    holdPlan(roomId, plan);
    const now = plan.positions.find((each) => each.speakerId === speakerId) ?? null;
    if (isSamePoint(now, change.to)) return { kind: 'same' };
    if (!isSamePoint(now, expected.point === undefined ? from : expected.point)) return { kind: 'changed' };
  }
  if (!plan) {
    // The page knows of no plan. One that somebody made meanwhile is not overwritten.
    const read = await readPlan(api, roomId);
    if (read.ok) plan = read.data;
    else if (read.error.code !== 'not_found') return failed(read.error);
    else {
      if (!change.to) return { kind: 'same' };
      const made = await callApi(() => api.client.PUT('/rooms/{roomId}/plan', { params: { path: { roomId } }, body: { ...change.basis } }));
      if (!made.ok) return made.error.code === 'forbidden' ? { kind: 'noSize' } : failed(made.error);
      plan = made.data;
    }
    holdPlan(roomId, plan);
  }
  const wanted = pointOnPlan(change, plan, room?.place ?? null);
  const point = wanted && clampToPlan(wanted, plan);
  const others = plan.positions.filter((each) => each.speakerId !== speakerId);
  if (!point) {
    const cleared = await deletePosition(api, roomId, speakerId);
    if (!cleared.ok) return failed(cleared.error);
    holdPlan(roomId, { ...plan, positions: others });
    return { kind: 'placed', point: null };
  }
  const put = await putPosition(api, roomId, speakerId, point);
  if (!put.ok) return { kind: 'failed', error: put.error, point };
  holdPlan(roomId, { ...plan, positions: [...others, { speakerId, x: put.data.x, y: put.data.y }] });
  return { kind: 'placed', point: { x: put.data.x, y: put.data.y } };
}
