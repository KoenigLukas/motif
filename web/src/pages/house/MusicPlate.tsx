import { useEffect, useLayoutEffect, useRef, type PointerEvent } from 'react';
import type { PlaybackSession } from '../../api';
import { exceedsDragThreshold } from './planGeometry';
import { SessionCover } from '../shared/SessionCover';
import type { HomePlace } from '../shared/usePlaceState';
import styles from './House.module.css';
import { useMovable } from './useMoveMusic';

/** Music on its way to another place, in the pixels of the picture. */
export interface Carried {
  readonly session: PlaybackSession;
  readonly from: HomePlace;
  readonly x: number;
  readonly y: number;
}

export interface MusicPlateProps {
  readonly place: HomePlace;
  readonly onCarry: (carried: Carried) => void;
  /** Let go: `carried` null, the way was taken back. */
  readonly onDrop: (carried: Carried | null) => void;
  readonly onTap: () => void;
}

/** The name of a place in the picture. While music that can move plays there it has its cover, to be dragged to another place. */
export function MusicPlate({ place, onCarry, onDrop, onTap }: MusicPlateProps) {
  const session = useMovable(place);
  const start = useRef<{ readonly pointerId: number; readonly x: number; readonly y: number } | null>(null);
  const isCarried = useRef(false);
  const latest = useRef(onDrop);
  useLayoutEffect(() => {
    latest.current = onDrop;
  });
  const sessionId = session?.id;
  // The music ends or the room goes while it is carried: no finger will let go of it here.
  useEffect(
    () => () => {
      if (isCarried.current) latest.current(null);
      start.current = null;
      isCarried.current = false;
    },
    [sessionId],
  );
  if (!session) return <b>{place.name}</b>;

  const at = (event: PointerEvent<HTMLElement>): Carried => {
    const { left, top } = event.currentTarget.closest('[data-house-picture]')!.getBoundingClientRect();
    return { session, from: place, x: event.clientX - left, y: event.clientY - top };
  };
  /** Another finger on the same plate says nothing. */
  const isHolding = ({ pointerId }: PointerEvent) => start.current?.pointerId === pointerId;
  const end = (carried: Carried | null) => {
    if (start.current && isCarried.current) onDrop(carried);
    else if (start.current && carried) onTap();
    start.current = null;
    isCarried.current = false;
  };
  return (
    <b
      className={styles.carries}
      data-carries=""
      onPointerDown={(event) => {
        if (event.button > 0 || !event.isPrimary) return;
        event.currentTarget.setPointerCapture(event.pointerId);
        start.current = { pointerId: event.pointerId, x: event.clientX, y: event.clientY };
      }}
      onPointerMove={(event) => {
        if (!start.current || !isHolding(event)) return;
        isCarried.current ||= exceedsDragThreshold(start.current, { x: event.clientX, y: event.clientY }, event.pointerType === 'mouse' ? 4 : 9);
        if (isCarried.current) onCarry(at(event));
      }}
      onPointerUp={(event) => {
        if (isHolding(event)) end(at(event));
      }}
      onPointerCancel={(event) => {
        if (isHolding(event)) end(null);
      }}
    >
      <SessionCover session={session} placeId={place.id} className={styles.plateCover} />
      {place.name}
    </b>
  );
}
