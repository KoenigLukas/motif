import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import type { Room } from '../../api';
import { IconButton, useToast } from '../../components';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { PlusIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { saveRoomMembers } from '../rooms/roomMembers';
import type { HomePlaces } from '../rooms/useHomePlaces';
import { AddSpeakersDialog } from '../shared/AddSpeakersDialog';
import { addedToastTitle, isTargetPlaying, playingReason } from '../shared/membersText';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './House.module.css';

const ADD = '[data-add-speakers]';

/** Opens the picker of the room's page. While the room plays, its speakers stay, and it says so once it is pressed. */
export function AddSpeakersButton({ room, isIcon = false, onPress }: {
  readonly room: Room;
  /** Beside the heading of the room's speakers: a plus with a hint, which gives the reason while the room plays. */
  readonly isIcon?: boolean;
  readonly onPress: () => void;
}) {
  const intl = useIntl();
  const reasonId = useId();
  const [showsReason, setShowsReason] = useState(false);
  const reason = isTargetPlaying('room', room.id, room.playback) ? playingReason(intl, room.name) : null;
  // Asked again with the next playback.
  if (reason === null && showsReason) setShowsReason(false);
  const label = intl.formatMessage({ id: 'components.members.addSpeakers' });
  const props = {
    'data-add-speakers': '',
    'aria-disabled': reason ? true : undefined,
    'aria-describedby': reason ? reasonId : undefined,
    onPress: () => (reason ? setShowsReason(true) : onPress()),
  };
  return (
    <div className={isIcon ? styles.addIcon : styles.addSpeakers}>
      {isIcon ? (
        <IconButton variant="quiet" aria-label={label} tooltip={reason ?? label} {...props}>
          <PlusIcon size="sm" aria-hidden="true" />
        </IconButton>
      ) : (
        <RacButton className={styles.member} {...props}>
          <PlusIcon size="sm" aria-hidden="true" />
          {label}
        </RacButton>
      )}
      {reason ? <p id={reasonId} role="status" className={showsReason ? styles.addReason : vhStyles.visuallyHidden}>{reason}</p> : null}
    </div>
  );
}

/** Adds speakers to a room, also ones of another room, and goes on to put them in their places. */
export function useAddSpeakers({ rooms, speakers }: Pick<HomePlaces, 'rooms' | 'speakers'>, onAdded: (roomId: string, speakerId: string) => void): {
  readonly open: (room: Room) => void;
  readonly dialog: ReactNode;
} {
  const intl = useIntl();
  const { api, refreshMe } = useSession();
  const { addToast } = useToast();
  const { focusAfterDialog } = useFocusHelpers();
  const [asked, setAsked] = useState<Room | null>(null);
  const added = useRef<string | undefined>(undefined);
  const latest = useRef(onAdded);
  useLayoutEffect(() => {
    latest.current = onAdded;
  });
  const room = asked && ((rooms.state.status === 'ready' ? rooms.state.data.find(({ id }) => id === asked.id) : undefined) ?? asked);
  const readAll = () => Promise.all([rooms.refresh(), speakers.refresh()]);
  return {
    open: setAsked,
    dialog: room ? (
      <AddSpeakersDialog
        variant="room"
        itemId={room.id}
        itemName={room.name}
        memberIds={new Set(room.members.map(({ id }) => id))}
        save={(change) => {
          added.current = change.addSpeakerIds?.[0];
          return saveRoomMembers(api, room.id, change);
        }}
        onRefused={async (error) => {
          if (error.kind !== 'network' && error.code === 'forbidden') void refreshMe();
          const [read] = await readAll();
          return { gone: read.ok && !read.data.some(({ id }) => id === room.id) };
        }}
        onClose={() => {
          setAsked(null);
          focusAfterDialog(() => document.querySelector<HTMLElement>(ADD) ?? mainHeading());
        }}
        onGone={() => {
          setAsked(null);
          void readAll();
        }}
        onAdded={(saved, list) => {
          setAsked(null);
          addToast({ variant: 'success', title: addedToastTitle(intl, list, room.name) });
          // Shown from the answer: a read that another event starts anew would leave the speaker out for a moment.
          if (rooms.state.status === 'ready') {
            const joined = new Set(saved.members.map(({ id }) => id));
            rooms.setData(rooms.state.data.map((each) => (each.id === saved.id ? saved : { ...each, members: each.members.filter(({ id }) => !joined.has(id)) })));
          }
          void readAll();
          const speakerId = added.current;
          if (speakerId === undefined) return;
          latest.current(room.id, speakerId);
          focusAfterDialog(() => document.querySelector<HTMLElement>(`[data-edit-speaker="${speakerId}"]`) ?? document.querySelector<HTMLElement>(ADD) ?? mainHeading());
        }}
      />
    ) : null,
  };
}
