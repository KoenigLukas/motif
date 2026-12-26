import { useId } from 'react';
import { useIntl } from 'react-intl';
import type { SpeakerRef } from '../../api';
import type { FloorControls } from './RoomPlanFloor';
import styles from './RoomPlan.module.css';

export interface RoomPlanTrayProps {
  /** The speakers that are not on the plan and that the caller may place. */
  readonly speakers: readonly SpeakerRef[];
  readonly controls: FloorControls;
  /** The speaker being dragged out of the tray. */
  readonly heldId: string | null;
}

/** Unplaced speakers under the plan: dragged onto it, or selected and put there by a tap on the plan. */
export function RoomPlanTray({ speakers, controls, heldId }: RoomPlanTrayProps) {
  const intl = useIntl();
  const titleId = useId();
  if (speakers.length === 0) {
    return null;
  }
  return (
    <div className={styles.tray}>
      <p id={titleId} className={styles.trayTitle}>
        {intl.formatMessage({ id: 'rooms.plan.notPlaced' })}
      </p>
      <ul className={styles.chips} aria-labelledby={titleId}>
        {speakers.map((speaker) => (
          <li key={speaker.id}>
            <button
              ref={controls.markerRef(speaker.id)}
              type="button"
              className={styles.chip}
              aria-pressed={controls.selectedId === speaker.id}
              aria-describedby={controls.helpId}
              aria-label={intl.formatList(
                [
                  speaker.name,
                  intl.formatMessage({ id: 'rooms.plan.notPlaced' }),
                  ...(speaker.online ? [] : [intl.formatMessage({ id: 'common.status.offline' })]),
                ],
                { type: 'unit', style: 'long' },
              )}
              data-offline={speaker.online ? undefined : ''}
              data-held={heldId === speaker.id ? '' : undefined}
              {...controls.controlProps(speaker.id)}
            >
              <span className={styles.chipDot} aria-hidden="true" />
              {speaker.name}
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
