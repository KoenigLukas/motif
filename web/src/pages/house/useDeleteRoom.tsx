import { useState, type ReactNode } from 'react';
import { callApi, noClient, type Room } from '../../api';
import { useToast } from '../../components';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useSession } from '../../session/SessionContext';
import { RoomDeleteDialog } from '../rooms/RoomDelete';
import type { HomePlaces } from '../rooms/useHomePlaces';
import type { Arranging } from './useArranging';

export const DELETE_ROOM = '[data-delete-room]';

/** "Delete room" while the house is edited: the question of the room's page, and the house stays open. Undo does not bring it back. */
export function useDeleteRoom({ isOn, places: { rooms, speakers }, removeRoom, onDeleted }: {
  readonly isOn: boolean;
  readonly places: Pick<HomePlaces, 'rooms' | 'speakers'>;
  readonly removeRoom: Arranging['removeRoom'];
  /** Before the house is without it. */
  readonly onDeleted: () => void;
}): { readonly open: (room: Room) => void; readonly dialog: ReactNode } {
  const { api } = useSession();
  const { addToast } = useToast();
  const { focusAfterDialog } = useFocusHelpers();
  const [asked, setAsked] = useState<{ readonly room: Room; readonly isGone: boolean } | null>(null);
  // The mode ended under the question, with the role.
  if (asked && !isOn) setAsked(null);
  const list = rooms.state.status === 'ready' ? rooms.state.data : [];
  // As it is now, so that the question says what plays now; one that is gone as it was.
  const room = asked && (list.find(({ id }) => id === asked.room.id) ?? asked.room);
  return {
    open: (each) => setAsked({ room: each, isGone: false }),
    dialog: room ? (
      <RoomDeleteDialog
        room={room}
        isOpen
        isGone={asked!.isGone}
        turn={(write) => removeRoom(room.id, write)}
        onReload={async () => {
          if (!api) return noClient();
          void rooms.refresh();
          return callApi(() => api.client.GET('/rooms/{roomId}', { params: { path: { roomId: room.id } } }));
        }}
        onClose={() => {
          setAsked(null);
          focusAfterDialog(() => document.querySelector<HTMLElement>(DELETE_ROOM) ?? mainHeading());
        }}
        onGone={() => setAsked({ room, isGone: true })}
        onDeleted={(warning) => {
          setAsked(null);
          onDeleted();
          rooms.setData(list.filter(({ id }) => id !== room.id));
          void rooms.refresh();
          // Its speakers have no room now.
          void speakers.refresh();
          if (warning) addToast({ variant: 'warning', title: warning.title, body: warning.lines.join(' ') });
          focusAfterDialog(mainHeading);
        }}
      />
    ) : null,
  };
}
