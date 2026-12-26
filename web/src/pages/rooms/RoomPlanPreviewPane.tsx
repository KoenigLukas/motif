import { useId, useMemo, type ButtonHTMLAttributes, type CSSProperties } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type PlaybackSession, type Room, type RoomPlan, type SpeakerRef } from '../../api';
import { Alert, Link, SectionPane, SkeletonBlock } from '../../components';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { PencilIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { sessionWave } from '../playback/playbackPresentation';
import { drawnY } from './planGeometry';
import { planDescription, shortName } from './planUnits';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './RoomPlanPreviewPane.module.css';

/** The metre lines are drawn 1, 5 or 10 m apart, so a hall is no grey sheet. */
export function gridStep(side: number): number {
  return side <= 1500 ? 100 : side <= 6000 ? 500 : 1000;
}

/** What makes a puck a control of the plan page: a button that is pressed to select it and dragged to move it. */
export interface PuckControl {
  /** The name of the button: the speaker and where it stands. */
  readonly label: string;
  /** The speaker is selected: the next tap on the plan moves it. */
  readonly pressed: boolean;
  /** `held`: under the finger. `saving`: its position is on the way. `keys`: moved by keys, not yet saved. */
  readonly state?: 'held' | 'saving' | 'keys';
  /** A word under the name while it is on the way. */
  readonly stateText?: string;
  readonly describedBy?: string;
  readonly register?: (element: HTMLButtonElement | null) => void;
  readonly props: Pick<ButtonHTMLAttributes<HTMLButtonElement>, 'onClick' | 'onPointerDown' | 'onKeyDown' | 'onBlur'> &
    Readonly<Record<`data-${string}`, string>>;
}

/** The playback each speaker is heard in, for the ring of its puck. */
export function useSoundOf(): (member: SpeakerRef) => PlaybackSession | undefined {
  const { sessions } = useSession();
  const sounding = useMemo(() => sessions.filter((session) => sessionWave(session) === 'moving'), [sessions]);
  return (member) =>
    member.online ? sounding.find(({ members }) => members.some(({ speaker }) => speaker.id === member.id)) : undefined;
}

/** One speaker on its place; while it sounds it wears a ring. */
export function Puck({
  member,
  left,
  top,
  sound,
  control,
}: {
  readonly member: SpeakerRef;
  /** In percent of the plan. */
  readonly left: number;
  readonly top: number;
  /** The playback it is heard in. */
  readonly sound: PlaybackSession | undefined;
  /** On the plan page of someone who may move it. */
  readonly control?: PuckControl;
}) {
  const shared = {
    className: styles.puck,
    style: { insetInlineStart: `${left}%`, insetBlockStart: `${top}%` },
    'data-offline': member.online ? undefined : '',
    'data-sounds': sound ? '' : undefined,
    'data-side': left < 18 ? 'start' : left > 82 ? 'end' : undefined,
    'data-up': top > 78 ? '' : undefined,
  };
  if (!control) {
    return (
      <span {...shared} aria-hidden="true">
        <span className={styles.puckName}>{shortName(member.name)}</span>
      </span>
    );
  }
  const { register, props, label, pressed, describedBy, state, stateText } = control;
  return (
    <button
      ref={register}
      type="button"
      {...shared}
      {...props}
      aria-label={label}
      aria-pressed={pressed}
      aria-describedby={describedBy}
      aria-busy={state === 'saving' || undefined}
      data-live=""
      data-pressed={pressed ? '' : undefined}
      data-state={state}
    >
      <span className={styles.puckName}>
        {shortName(member.name)}
        {stateText ? <span className={styles.puckState}>{` · ${stateText}`}</span> : null}
      </span>
    </button>
  );
}

/** The room from above: its speakers as discs that wear a ring while they sound. To look at; the page behind it edits. */
function PlanPicture({ room, plan }: { readonly room: Room; readonly plan: RoomPlan }) {
  const soundOf = useSoundOf();
  const { width, height } = plan;
  const step = gridStep(Math.max(width, height));
  return (
    <span
      className={styles.room}
      style={
        {
          '--ratio': width / height,
          '--step-x': `${(step / width) * 100}%`,
          '--step-y': `${(step / height) * 100}%`,
        } as CSSProperties
      }
    >
      {plan.positions.map(({ speakerId, x, y }) => {
        const member = room.members.find(({ id }) => id === speakerId);
        if (!member) return null;
        return (
          <Puck
            key={speakerId}
            member={member}
            left={(x / width) * 100}
            top={(drawnY(y, plan) / height) * 100}
            sound={soundOf(member)}
          />
        );
      })}
    </span>
  );
}

/** Reads the plan of a room that has one; a failure stays in this pane, the rest of the page works. */
function PlanOfRoom({ room }: { readonly room: Room }) {
  const { api } = useSession();
  const intl = useIntl();
  const aboutId = useId();
  const { id: roomId } = room;
  const resource = useResource<RoomPlan>(async (signal) =>
    api
      ? callApi(() => api.client.GET('/rooms/{roomId}/plan', { params: { path: { roomId } }, signal }))
      : noClient(),
  );
  const { state, refresh, retry } = resource;
  useLiveRead({
    resourceTypes: ['roomPlan', 'rights'],
    match: ({ resourceType, resourceId }) => resourceType !== 'roomPlan' || resourceId === undefined || resourceId === roomId,
    read: refresh,
  });
  if (state.status === 'error') {
    return (
      <Alert
        variant="danger"
        title={intl.formatMessage({ id: 'rooms.detail.planFailed' })}
        action={{ label: intl.formatMessage({ id: 'common.action.retry' }), onPress: retry }}
      />
    );
  }
  if (state.status !== 'ready') {
    return <div className={styles.waiting} aria-hidden="true"><SkeletonBlock variant="picture" /></div>;
  }
  const plan = state.data;
  const placed = plan.positions.filter(({ speakerId }) => room.members.some(({ id }) => id === speakerId)).length;
  return (
    <>
      <Link
        href={`/rooms/${roomId}/plan`}
        className={styles.open}
        aria-label={intl.formatMessage({ id: 'rooms.detail.roomPlan' })}
        aria-describedby={aboutId}
      >
        <PlanPicture room={room} plan={plan} />
      </Link>
      <p id={aboutId} className={vhStyles.visuallyHidden}>
        {planDescription(intl, room.name, plan, placed, room.members.length)}
      </p>
    </>
  );
}

/** The floor plan on the room's page: the picture opens the plan. Without one, who manages the room can draw it. */
export function RoomPlanPreviewPane({ room }: { readonly room: Room }) {
  const intl = useIntl();
  const href = `/rooms/${room.id}/plan`;
  const { manage } = room.rights;
  if (!room.hasPlan && !manage) return null;
  return (
    <SectionPane
      title={intl.formatMessage({ id: 'rooms.detail.roomPlan' })}
      tool={
        room.hasPlan && manage ? (
          <Link variant="onPane" href={href} aria-label={intl.formatMessage({ id: 'rooms.detail.editPlan' })}>
            <PencilIcon size="sm" />
            {intl.formatMessage({ id: 'common.action.edit' })}
          </Link>
        ) : undefined
      }
    >
      {room.hasPlan ? (
        <PlanOfRoom room={room} />
      ) : (
        <Link href={href} className={styles.draw}>
          <PencilIcon />
          <span>{intl.formatMessage({ id: 'rooms.detail.drawPlan' })}</span>
        </Link>
      )}
    </SectionPane>
  );
}
