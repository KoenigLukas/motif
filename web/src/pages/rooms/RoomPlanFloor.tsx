import type { CSSProperties, Ref } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { RoomPlan, SpeakerRef } from '../../api';
import { drawnY, type PlanPoint } from './planGeometry';
import { formatMetres, planDescription, positionText } from './planUnits';
import { gridStep, Puck, useSoundOf, type PuckControl } from './RoomPlanPreviewPane';
import styles from './RoomPlan.module.css';

/** Playback marks of a member, from `listSpeakers` (RP-5). */
export type PlanPlaybackMark = 'starting' | 'playing' | 'busy';

/** What a marker's words say besides its place: offline, playing, on its way. */
export function markWords(
  intl: IntlShape,
  member: Pick<SpeakerRef, 'online'>,
  mark: PlanPlaybackMark | undefined,
): string[] {
  const words: string[] = [];
  if (!member.online) {
    words.push(intl.formatMessage({ id: 'common.status.offline' }));
  }
  if (mark === 'playing') {
    words.push(intl.formatMessage({ id: 'rooms.plan.markPlaying' }));
  } else if (mark === 'starting') {
    words.push(intl.formatMessage({ id: 'rooms.list.starting' }));
  } else if (mark === 'busy') {
    words.push(intl.formatMessage({ id: 'rooms.plan.markInUse' }));
  }
  return words;
}

/** A marker on the floor: where it stands now, and why that is not where the server has it. */
export interface FloorMarker {
  readonly member: SpeakerRef;
  readonly point: PlanPoint;
  readonly state?: 'held' | 'keys' | 'saving';
  readonly mark?: PlanPlaybackMark;
  /** The caller may move this speaker: it is a button. */
  readonly canMove: boolean;
}

/** The controls of a floor whose markers move; without them it is a picture. */
export interface FloorControls {
  readonly selectedId: string | null;
  /** The props one marker or chip needs (`useRoomPlanMoves`). */
  readonly controlProps: (speakerId: string) => PuckControl['props'];
  readonly onFloorClick: (event: { clientX: number; clientY: number; target: EventTarget }) => void;
  readonly onFloorMouseDown: (event: { target: EventTarget; preventDefault: () => void }) => void;
  readonly markerRef: (speakerId: string) => (element: HTMLButtonElement | null) => void;
  /** The id of the text that tells how a marker is moved. */
  readonly helpId: string;
}

export interface RoomPlanFloorProps {
  readonly roomName: string;
  readonly plan: RoomPlan;
  readonly markers: readonly FloorMarker[];
  /** Members that have a position on the plan. */
  readonly placedCount: number;
  readonly memberCount: number;
  readonly floorRef: Ref<HTMLDivElement>;
  readonly controls: FloorControls | null;
}

/**
 * The room from above (FEAT-163): the floor with its metre lines and measures, the speakers on it as
 * discs that wear a ring while they sound. Where the caller may move them, each is a button: a drag beyond a few
 * pixels moves it, a tap selects it. `y` counts from the bottom (D-206).
 */
export function RoomPlanFloor({ roomName, plan, markers, placedCount, memberCount, floorRef, controls }: RoomPlanFloorProps) {
  const intl = useIntl();
  const soundOf = useSoundOf();
  const { width, height } = plan;
  const step = gridStep(Math.max(width, height));
  const metres = (cm: number) => `${formatMetres(intl, cm)} ${intl.formatMessage({ id: 'rooms.plan.unitMetres' })}`;
  const description = planDescription(intl, roomName, plan, placedCount, memberCount);
  const hasControls = controls !== null;
  return (
    <div
      className={styles.plan}
      style={
        {
          '--ratio': width / height,
          '--step-x': `${(step / width) * 100}%`,
          '--step-y': `${(step / height) * 100}%`,
        } as CSSProperties
      }
    >
      <span className={styles.across} aria-hidden="true">
        {metres(width)}
      </span>
      <span className={styles.down} aria-hidden="true">
        {metres(height)}
      </span>
      {/* A tap on the floor is the pointer's way to put the selected speaker there; the keys move it on the marker itself. */}
      {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events */}
      <div
        ref={floorRef}
        className={styles.floor}
        role={hasControls ? 'group' : 'img'}
        aria-label={description}
        onClick={hasControls ? controls.onFloorClick : undefined}
        onMouseDown={hasControls ? controls.onFloorMouseDown : undefined}
      >
        {markers.map(({ member, point, state, mark, canMove }) => {
          const words = [
            positionText(intl, point.x, point.y),
            ...markWords(intl, member, mark),
            ...(state === 'saving'
              ? [intl.formatMessage({ id: 'rooms.plan.saving' })]
              : state === 'keys'
                ? [intl.formatMessage({ id: 'rooms.plan.unsaved' })]
                : []),
          ];
          return (
            <Puck
              key={member.id}
              member={member}
              left={(point.x / width) * 100}
              top={(drawnY(point.y, plan) / height) * 100}
              sound={soundOf(member)}
              control={
                controls && canMove
                  ? {
                      label: intl.formatList([member.name, ...words], { type: 'unit', style: 'long' }),
                      pressed: controls.selectedId === member.id,
                      state,
                      stateText:
                        state === 'saving'
                          ? intl.formatMessage({ id: 'rooms.plan.saving' })
                          : state === 'keys'
                            ? intl.formatMessage({ id: 'rooms.plan.unsaved' })
                            : undefined,
                      describedBy: controls.helpId,
                      register: controls.markerRef(member.id),
                      props: controls.controlProps(member.id),
                    }
                  : undefined
              }
            />
          );
        })}
      </div>
    </div>
  );
}
