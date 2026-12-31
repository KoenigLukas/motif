import { useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { Button as RacButton, type ButtonProps } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { callApi, type PlaybackSession, type Room } from '../../api';
import { Button, ConfirmDialog } from '../../components';
import { usePendingButton } from '../../components/usePendingButton';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { LoaderIcon, WholeFloorIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { takesPlaces } from '../playback/player/playbackPlaces';
import { joinNames } from '../shared/format';
import { addPlace, busyWith } from '../shared/placeTargets';
import { roomsOnFloor, type Floor } from '../shared/useFloors';
import { useLateNotice } from '../shared/useLateNotice';
import { useFocusLost } from '../shared/usePlaceState';
import spinner from '../../components/Button.module.css';
import styles from './House.module.css';

/** The other rooms of a floor, by what the playback can do with each (FR-APP-018, D-288). */
interface FloorPlan {
  readonly session: PlaybackSession;
  readonly from: Room;
  /** All their speakers that are on play it already. */
  readonly present: readonly Room[];
  readonly noUse: readonly Room[];
  readonly offline: readonly Room[];
  readonly open: readonly Room[];
  /** Those of `open` where other music plays that this user may stop. */
  readonly busy: readonly Room[];
  /** That other music. */
  readonly busySessionIds: readonly string[];
}

/** The playback that can go to the floor: this user's to control, and not bound to its speakers as Spotify is. */
export const goesToFloor = (session: PlaybackSession) => session.canControl && session.source.kind !== 'spotify' && takesPlaces(session);

const holds = (session: PlaybackSession, speakerId: string) => session.members.some(({ speaker }) => speaker.id === speakerId);

export function floorPlan(
  floors: readonly Floor[],
  rooms: readonly Room[],
  from: Room,
  session: PlaybackSession,
  sessions: readonly PlaybackSession[],
): FloorPlan {
  // A room without a floor, or on one that is not known, has no floor to play on.
  const floor = floors.find(({ id }) => id === from.floorId);
  const others = floor ? roomsOnFloor(floors, rooms)(floor.id).filter(({ id }) => id !== from.id) : [];
  const present: Room[] = [];
  const noUse: Room[] = [];
  const offline: Room[] = [];
  const open: Room[] = [];
  const busy: Room[] = [];
  const busySessionIds = new Set<string>();
  for (const room of others) {
    const online = room.members.filter((member) => member.online);
    const missing = online.filter(({ id }) => !holds(session, id));
    if (missing.length === 0 && room.members.some(({ id }) => holds(session, id))) present.push(room);
    else if (!room.rights.use) noUse.push(room);
    else if (online.length === 0) offline.push(room);
    else {
      open.push(room);
      const taken = sessions.filter(
        (other) => other.id !== session.id && other.lifecycle === 'active' && other.canControl && missing.some(({ id }) => holds(other, id)),
      );
      if (taken.length > 0) busy.push(room);
      for (const { id } of taken) busySessionIds.add(id);
    }
  }
  return { session, from, present, noUse, offline, open, busy, busySessionIds: [...busySessionIds] };
}

// The playbacks that are on their way to a floor. Kept outside the page: a run goes on when the page is left, and
// whoever comes back to it cannot start a second one.
const running = new Set<string>();
const listeners = new Set<() => void>();
function setRunning(sessionId: string, isRunning: boolean): void {
  if (isRunning) running.add(sessionId);
  else running.delete(sessionId);
  listeners.forEach((listener) => listener());
}
const watchRuns = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};
export const useIsGoingToFloor = (sessionId: string | undefined) => useSyncExternalStore(watchRuns, () => sessionId !== undefined && running.has(sessionId));

export interface WholeFloor {
  readonly play: (plan: FloorPlan) => void;
  /** The question about the rooms where other music plays. */
  readonly question: ReactNode;
}

/** Adds the other rooms of a floor to a playback, one after another, and tells once how it went. */
export function useWholeFloor(rooms: readonly Room[]): WholeFloor {
  const { api, refreshSessions } = useSession();
  const { isSameUser, tell } = useLateNotice();
  const intl = useIntl();
  const [asked, setAsked] = useState<FloorPlan | null>(null);
  const { focusAfterDialog } = useFocusHelpers();

  /** `taken`: the playbacks that may lose speakers; null: the busy rooms are left out. */
  const run = async (plan: FloorPlan, taken: readonly string[] | null) => {
    const { session, from } = plan;
    if (!api || running.has(session.id)) return;
    setRunning(session.id, true);
    const added: Room[] = [];
    const offline = [...plan.offline];
    const busy: Room[] = [];
    const inUse: Room[] = [];
    const failed: { readonly room: Room; readonly error: NormalizedApiError }[] = [];
    let stopped: 'ended' | 'changed' | null = null;

    /** Whether the playback is still the one of the room the user started from. */
    const stillThere = async (): Promise<typeof stopped> => {
      const now = await callApi(() => api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId: session.id } } }));
      if (!now.ok) return now.error.code === 'not_found' ? 'ended' : null;
      if (now.data.lifecycle !== 'active' || now.data.sourceStatus === 'source_error') return 'ended';
      return now.data.canControl && from.members.some(({ id }) => holds(now.data, id)) ? null : 'changed';
    };

    try {
      for (const room of plan.open) {
        const isBusy = plan.busy.includes(room);
        if (isBusy && taken === null) {
          busy.push(room);
          continue;
        }
        stopped = await stillThere();
        // After a sign-out the next room would be added in the name of whoever reads the tab now.
        if (stopped !== null || !isSameUser()) break;
        const result = await addPlace(api, session.id, { kind: 'room', id: room.id }, isBusy ? taken : null);
        if (result.ok) {
          added.push(room);
          continue;
        }
        const { error } = result;
        const holders = busyWith(error);
        if (holders !== null) (holders.length > 0 ? busy : inUse).push(room);
        else if (error.code === 'no_online_member') offline.push(room);
        else if (error.code === 'session_not_active') stopped = 'ended';
        else {
          // Either the room or the playback is gone.
          if (error.code === 'not_found') stopped = await stillThere();
          if (stopped === null) failed.push({ room, error });
        }
        if (stopped !== null) break;
      }
    } finally {
      setRunning(session.id, false);
    }
    void refreshSessions();

    const names = (list: readonly Room[]) => joinNames(intl, list.map(({ name }) => name));
    const sentences = [
      stopped !== null && added.length > 0 ? intl.formatMessage({ id: 'house.floor.added' }, { names: names(added) }) : null,
      ...(
        [
          ['house.floor.busy', busy],
          ['house.floor.inUse', inUse],
          ['house.floor.offline', offline],
          ['house.floor.noUse', plan.noUse],
        ] as const
      ).map(([id, list]) => (list.length > 0 ? intl.formatMessage({ id }, { names: names(list) }) : null)),
      ...failed.map(({ room, error }) => intl.formatMessage({ id: 'house.floor.failed' }, { name: room.name, reason: apiErrorTexts(intl, error).message })),
    ].filter((sentence) => sentence !== null);
    const all = [from, ...plan.present, ...added];
    const title =
      stopped !== null
        ? intl.formatMessage({ id: stopped === 'ended' ? 'house.floor.ended' : 'house.floor.changed' })
        : added.length > 0
          ? intl.formatMessage({ id: 'house.floor.done' }, { names: names(all), count: all.length })
          : intl.formatMessage({ id: 'house.floor.none' });
    tell({
      variant: stopped === null && added.length > 0 && failed.length === 0 ? 'success' : 'warning',
      title,
      ...(sentences.length > 0 ? { body: sentences.join(' ') } : {}),
    });
  };

  const close = () => {
    setAsked(null);
    // The music may have ended meanwhile, and its button with it: the focus stays with the room then.
    focusAfterDialog(() => (document.activeElement === document.body ? (document.querySelector<HTMLElement>(`.${styles.place} h2`) ?? mainHeading()) : null));
  };

  const confirm = (takesAlong: boolean) => {
    if (!asked) return;
    close();
    // A room that left the floor while the question was open is not of it any more.
    const still = (list: readonly Room[]) => list.filter(({ id }) => rooms.find((room) => room.id === id)?.floorId === asked.from.floorId);
    void run({ ...asked, open: still(asked.open), offline: still(asked.offline), noUse: still(asked.noUse) }, takesAlong ? asked.busySessionIds : null);
  };

  return {
    play: (plan) => (plan.busy.length > 0 ? setAsked(plan) : void run(plan, null)),
    question: asked ? (
      <ConfirmDialog
        isOpen
        title={intl.formatMessage({ id: 'house.floor.askTitle' })}
        description={intl.formatMessage(
          { id: 'house.floor.ask' },
          { names: joinNames(intl, asked.busy.map(({ name }) => name)), count: asked.busy.length },
        )}
        confirmLabel={intl.formatMessage({ id: 'house.floor.take' })}
        confirmVariant="primary"
        onConfirm={() => confirm(true)}
        onCancel={close}
        leading={
          <Button type="button" variant="secondary" onPress={() => confirm(false)}>
            {intl.formatMessage({ id: 'house.floor.leave' })}
          </Button>
        }
      />
    ) : null,
  };
}

/** "Whole floor". It shows that it runs, and takes no second press meanwhile. */
export function WholeFloorButton({ isRunning, onPress }: { readonly isRunning: boolean; readonly onPress: () => void }) {
  const intl = useIntl();
  const ref = useRef<HTMLButtonElement>(null);
  const props: ButtonProps = { onPress };
  const { ref: setRef, withInteractions, pendingProps, onFocusChange } = usePendingButton({ isPending: isRunning, ref, props });
  // Once the whole floor plays, the button goes; the focus stays with the room.
  useFocusLost(ref, () => ref.current?.closest(`.${styles.place}`)?.querySelector('h2')?.focus({ preventScroll: true }));
  return (
    <RacButton ref={setRef} className={styles.musicAction} aria-label={intl.formatMessage({ id: 'house.floor.label' })} {...withInteractions(props)} {...pendingProps} onFocusChange={onFocusChange}>
      {isRunning ? <LoaderIcon size="sm" className={spinner.spinnerIcon} aria-hidden="true" /> : <WholeFloorIcon size="sm" />}
      {intl.formatMessage({ id: 'house.floor.short' })}
    </RacButton>
  );
}
