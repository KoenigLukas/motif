import type { ReactNode } from 'react';
import type { SessionSlotContext } from '../PlaybackSessionSlots';
import styles from './StopPlace.module.css';

/** The key row of the player with Stop behind it (D-266). On a phone Stop stands beside the song: `PlayerWords`. */
export function KeysWithStop({
  context: { attachStop, isPhone },
  children,
}: {
  readonly context: SessionSlotContext;
  readonly children?: ReactNode;
}) {
  if (isPhone || attachStop === undefined) return children;
  return (
    <div className={styles.row}>
      {children}
      <div ref={attachStop} />
    </div>
  );
}
