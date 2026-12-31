import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type Room, type RoomPlan } from '../../api';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import type { Resource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import type { PlanSize } from './planGeometry';
import { RoomPlanDeleteDialog } from './RoomPlanDelete';
import { RoomPlanSizeDialog } from './RoomPlanSizeDialog';
import { useLateNotice } from '../shared/useLateNotice';
import type { HouseModel } from './HouseView';
import { cm } from './snapping';
import { floorOf, isPlanUnread, placeAt, positionsOf } from './steps';
import type { Arranging } from './useArranging';
import type { Plans } from './useHouse';

/**
 * "Exact size": the size of one room's plan in numbers. While the house is edited its size is a step
 * like one by a wall (setRoomPlaces). While speakers are moved it is written to its plan (putRoomPlan), which
 * who manages the room may do. Either way it goes in its turn and can be taken back. There its plan can also be
 * deleted (deleteRoomPlan), which cannot be taken back.
 */
export function useExactSize({ mode, chosenId, list, plans, arranging, model }: {
  /** Null: neither, and no dialog. */
  readonly mode: 'house' | 'speakers' | null;
  /** The room that is chosen while nothing is in the hand: a dialog that still waits is only for that one. */
  readonly chosenId: string | null;
  readonly list: Pick<Resource<readonly Room[]>, 'refresh'>;
  readonly plans: Pick<Resource<Plans>, 'refresh'> & { readonly failed: ReadonlySet<string> };
  readonly arranging: Arranging;
  readonly model: HouseModel | null;
}): { readonly open: (roomId: string) => void; readonly dialog: ReactNode } {
  const { api } = useSession();
  const intl = useIntl();
  const late = useLateNotice();
  const { tell } = late;
  const { focusAfterDialog } = useFocusHelpers();
  const [asked, setAsked] = useState<{ readonly roomId: string; readonly isGone: boolean; readonly isDeleting?: boolean; readonly isWaiting?: boolean } | null>(null);
  const close = () => setAsked(null);
  /** What opened the dialog. */
  const opener = useRef<HTMLElement | null>(null);
  /** The confirmation was opened from the first dialog, which is gone: the focus goes back to what opened that. */
  const closeDelete = () => {
    close();
    focusAfterDialog(() => opener.current);
  };
  /** The room whose plan did not come for the dialog that waited. */
  const [missed, setMissed] = useState<{ readonly name: string } | null>(null);
  const room = arranging.settled.find(({ id }) => id === asked?.roomId);
  const isUnread = room !== undefined && isPlanUnread(room, arranging.settledPlans);
  // The dialog waits for a plan that is on its way: its numbers and its questions come from it.
  if (asked && (mode === null || (asked.isWaiting && chosenId !== asked.roomId))) setAsked(null);
  else if (asked?.isWaiting && !isUnread) setAsked({ ...asked, isWaiting: false });
  else if (asked?.isWaiting && plans.failed.has(asked.roomId)) {
    setAsked(null);
    setMissed({ name: room!.name });
  }
  useEffect(() => {
    if (!missed) return;
    tell({ variant: 'warning', title: intl.formatMessage({ id: 'house.edit.sizeUnread' }, { name: missed.name }) });
    // The button for the size goes with the plan.
    focusAfterDialog(() => (document.activeElement === document.body ? mainHeading() : null));
  }, [missed, tell, intl, focusAfterDialog]);

  function send(to: PlanSize) {
    close();
    const drawn = model?.levels.flatMap((level) => level.rooms).find(({ id }) => id === room?.id);
    if (!room || !drawn) return;
    const plan = arranging.settledPlans?.get(room.id);
    const from = plan ? { width: plan.width, height: plan.height } : { width: cm(drawn.width), height: cm(drawn.depth) };
    const here = { floorId: floorOf(room), place: placeAt(drawn) };
    arranging.change({
      roomId: room.id, name: room.name, seen: room.place ?? null, from: here, to: here,
      stands: arranging.standsOn(model!.levels, [here.floorId], room.id),
      size: { from, to, positions: positionsOf(plan) },
    });
  }

  function saved(_: RoomPlan, { cleared }: { readonly cleared: number }) {
    close();
    const name = room!.name;
    arranging.say(intl.formatMessage({ id: 'house.edit.sized' }, { name }));
    if (cleared > 0) late.tell({ variant: 'info', title: intl.formatMessage({ id: 'rooms.plan.resizedToast' }, { name, cleared }) });
  }

  const onReload = async () => {
    if (!api) return noClient();
    void plans.refresh();
    void list.refresh();
    return callApi(() => api.client.GET('/rooms/{roomId}', { params: { path: { roomId: asked!.roomId } } }));
  };
  const onGone = () => setAsked({ ...asked!, isGone: true });
  const placed = room && arranging.settledPlans?.get(room.id)?.positions.filter(({ speakerId }) => room.members.some(({ id }) => id === speakerId)).length;

  return {
    open: (roomId) => {
      opener.current = document.activeElement as HTMLElement | null;
      setAsked({ roomId, isGone: false, isWaiting: true });
    },
    dialog: !asked || !room || asked.isWaiting ? null : asked.isDeleting ? (
      <RoomPlanDeleteDialog
        room={room}
        placedCount={placed ?? 0}
        isOpen
        isGone={asked.isGone}
        turn={(write) => arranging.removePlan(room.id, room.name, write)}
        onClose={closeDelete}
        onDeleted={() => {
          closeDelete();
          late.tell({ variant: 'success', title: intl.formatMessage({ id: 'rooms.plan.deletedToast' }, { name: room.name }) });
        }}
        onGone={onGone}
        onReload={onReload}
      />
    ) : (
      <RoomPlanSizeDialog
        room={room}
        plan={arranging.settledPlans?.get(room.id) ?? null}
        isOpen
        isGone={asked.isGone}
        // Someone else made its plan while the dialog was open: it opens again with the size of that.
        onUnread={isUnread ? () => setAsked({ ...asked, isWaiting: true }) : undefined}
        {...(mode === 'house' ? { send } : {
          turn: (write) => arranging.resize(room.id, room.name, write),
          onDeletePlan: () => setAsked({ ...asked, isDeleting: true }),
        })}
        onClose={close}
        onSaved={saved}
        onGone={onGone}
        onReload={onReload}
      />
    ),
  };
}
