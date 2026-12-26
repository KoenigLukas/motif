import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useParams } from 'react-router';
import { type ApiResult, callApi, noClient, type Room, type RoomPlan, type Speaker, type SpeakerRef } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  ErrorAlert,
  Button,
  EmptyState,
  PageHeader,
  SectionPane,
  SkeletonList,
  useToast,
  type SettingRowProps,
} from '../../components';
import { apiErrorTexts, type NormalizedApiError, isMissingError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import { usePlacePlayback } from '../shared/usePlacePlayback';
import { useResource } from '../../hooks/useResource';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { MissingItemState } from '../shared/MissingItemState';
import type { PlanPoint } from './planGeometry';
import { RoomPlanDeleteDialog } from './RoomPlanDelete';
import { RoomPlanFloor, type FloorControls, type FloorMarker, type PlanPlaybackMark } from './RoomPlanFloor';
import { useRoomPlanMoves } from './RoomPlanMoves';
import { RoomPlanPositionDialog } from './RoomPlanPositionDialog';
import { RoomPlanSizeDialog } from './RoomPlanSizeDialog';
import { RoomPlanSpeakerList } from './RoomPlanSpeakerList';
import { RoomPlanTray } from './RoomPlanTray';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './RoomPlan.module.css';

/** What the screen holds: the room decides the page, the plan is read only when it has one (RP-2). */
export interface PlanView {
  readonly room: Room;
  readonly plan: RoomPlan | null;
  /** The plan read failed after the room answered: the alert sits in the plan section (State 10). */
  readonly planError: NormalizedApiError | null;
}

/**
 * /rooms/:roomId/plan (CD4 RP-1 to RP-20, FEAT-163): the room from above in glass. Who may move a speaker
 * drags it, or selects it and taps the plan, or moves it with the arrow keys, or enters its exact position
 * in the row menu (`RoomPlanMoves`); everyone else sees the same plan read-only. `listSpeakers` is read
 * beside the room for each member's `rights.manage` and playback marks.
 */
export function RoomPlanPage() {
  const { roomId } = useParams<{ roomId: string }>();
  if (!roomId || !UUID_PATTERN.test(roomId)) {
    return <MissingPlanRoom />;
  }
  // The key drops all state (an open dialog, the held plan) when the ID changes (M9).
  return <RoomPlanBody key={roomId} roomId={roomId} />;
}

const nextFrame = (callback: () => void): (() => void) => {
  if (typeof window.requestAnimationFrame === 'function') {
    const id = window.requestAnimationFrame(callback);
    return () => window.cancelAnimationFrame(id);
  }
  const id = window.setTimeout(callback, 16);
  return () => window.clearTimeout(id);
};

/**
 * Focuses `target` once no dialog is on the page any more, one frame after the dialog's focus
 * scope scheduled its restore (so that restore runs first). Gives up after about half a second.
 */
function focusAfterDialogs(target: () => HTMLElement | null): () => void {
  let cancel = () => {};
  const attempt = (left: number) => {
    cancel = nextFrame(() => {
      if (document.querySelector('[role="alertdialog"]') && left > 0) {
        attempt(left - 1);
        return;
      }
      target()?.focus();
    });
  };
  attempt(30);
  return () => cancel();
}

function MissingPlanRoom() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'rooms.detail.titleNotFound' }));
  return <MissingItemState listHref="/rooms" listLabel={intl.formatMessage({ id: 'rooms.detail.goToRooms' })} />;
}

function RoomPlanBody({ roomId }: { readonly roomId: string }) {
  const { api, me } = useSession();
  const intl = useIntl();
  const retryLabel = intl.formatMessage({ id: 'common.action.retry' });
  const { addToast } = useToast();
  const [isSizing, setIsSizing] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [gone, setGone] = useState(false);
  /** RP-20: the plan disappeared on a re-read that was not this user's own deletion. */
  const [deletedElsewhere, setDeletedElsewhere] = useState(false);
  const [pendingFocus, setPendingFocus] = useState<'size' | 'create' | null>(null);
  const sizeButtonRef = useRef<HTMLButtonElement>(null);
  const createButtonRef = useRef<HTMLButtonElement>(null);
  const floorRef = useRef<HTMLDivElement>(null);
  const markerButtons = useRef(new Map<string, HTMLButtonElement>());
  /** The exact-position dialog: for which speaker, and prefilled with what. */
  const [exact, setExact] = useState<{ speakerId: string; name: string; initial: PlanPoint | null } | null>(null);
  const held = useRef<PlanView | null>(null);

  const resource = useResource<PlanView>(async (signal): Promise<ApiResult<PlanView>> => {
    if (!api) {
      return noClient();
    }
    const readRoom = () =>
      callApi(() => api.client.GET('/rooms/{roomId}', { params: { path: { roomId } }, signal }));
    const roomResult = await readRoom();
    if (!roomResult.ok) {
      return roomResult;
    }
    let room = roomResult.data;
    let plan: RoomPlan | null = null;
    let planError: NormalizedApiError | null = null;
    if (room.hasPlan) {
      const planResult = await callApi(() =>
        api.client.GET('/rooms/{roomId}/plan', { params: { path: { roomId } }, signal }),
      );
      if (planResult.ok) {
        plan = planResult.data;
      } else if (planResult.error.code === 'not_found') {
        // After a 200 room, a 404 plan is "no plan" (deleted meanwhile), never a hidden room (RP-2):
        // the room is read again and decides between the empty state and "Page not found".
        const again = await readRoom();
        if (!again.ok) {
          return again;
        }
        room = again.data;
      } else {
        planError = planResult.error;
        // A failed re-read keeps the plan already on screen (FR-APP-006).
        plan = held.current?.plan ?? null;
      }
    }
    const previous = held.current;
    if (previous?.plan && plan === null && planError === null) {
      setDeletedElsewhere(true);
    } else if (plan !== null) {
      setDeletedElsewhere(false);
    }
    return { ok: true, status: 200, data: { room, plan, planError } };
  });
  const { state } = resource;
  const view = state.status === 'ready' ? state.data : null;
  useEffect(() => {
    held.current = view;
  });

  // Live updates (CD4 room-plan "Live updates"): roomPlan and room of this id re-read the room and
  // the plan; any speaker event re-reads them (a member's online state, or a member that joined or
  // left); rights re-evaluates every control (FR-APP-003). A 404 is "Page not found" in place.
  const live = useLiveRead({
    resourceTypes: ['roomPlan', 'room', 'speaker', 'rights'],
    match: (event) =>
      (event.resourceType !== 'room' && event.resourceType !== 'roomPlan') ||
      event.resourceId === undefined ||
      event.resourceId === roomId,
    read: resource.refresh,
    onNotFound: () => setGone(true),
  });

  const notFound =
    gone ||
    (state.status === 'error' && isMissingError(state.error));

  const room = view?.room ?? null;
  const place = usePlacePlayback(roomId, room?.playback ?? null);
  const plan = view?.plan ?? null;

  // Positions of members only; a position of a speaker not in `members` is a race between the two
  // reads (E11): it is not drawn, and the room and plan are read once more.
  const { positions, strays } = useMemo(() => {
    const byId = new Map<string, PlanPoint>();
    let stray = 0;
    for (const position of plan?.positions ?? []) {
      if (room?.members.some((m) => m.id === position.speakerId)) {
        byId.set(position.speakerId, { x: position.x, y: position.y });
      } else {
        stray += 1;
      }
    }
    return { positions: byId, strays: stray };
  }, [plan, room]);
  const strayReread = useRef<RoomPlan | null>(null);
  useEffect(() => {
    if (strays > 0 && plan && strayReread.current !== plan) {
      strayReread.current = plan;
      void resource.refresh();
    }
  }, [strays, plan, resource]);

  // RP-5, RP-6: SpeakerRef has no rights and no playback, so the speakers are read beside the room
  // (as MB-1). Until it answers the rows have no position control and no playback mark.
  const speakers = useResource<readonly Speaker[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/speakers', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  useLiveRead({
    resourceTypes: ['speaker', 'playbackSession', 'room', 'rights'],
    read: speakers.refresh,
  });
  const speakersById = useMemo(
    () =>
      new Map(
        (speakers.state.status === 'ready' ? speakers.state.data : []).map((speaker) => [speaker.id, speaker]),
      ),
    [speakers.state],
  );
  const playback = useMemo(() => {
    if (speakers.state.status !== 'ready') {
      return undefined;
    }
    const marks = new Map<string, PlanPlaybackMark>();
    for (const speaker of speakers.state.data) {
      if (speaker.playback.state !== 'idle') {
        marks.set(speaker.id, speaker.playback.state);
      }
    }
    return marks;
  }, [speakers.state]);
  /** Position controls only where the room's and the speaker's `rights.manage` are both true (RP-6). */
  const canPlace = (speakerId: string) =>
    Boolean(room?.rights.manage && speakersById.get(speakerId)?.rights.manage);

  const floorHelpId = useId();
  const moves = useRoomPlanMoves({
    view,
    positions,
    setData: resource.setData,
    refresh: resource.refresh,
    refreshSpeakers: speakers.refresh,
    canMove: canPlace,
    floorRef,
  });
  // The focus was on a chip, a marker or Undo that is gone: it goes to where the speaker is now. One that the
  // user has moved elsewhere meanwhile stays there.
  const { focusRequest, clearFocusRequest } = moves;
  useEffect(() => {
    if (focusRequest) {
      if (document.activeElement === null || document.activeElement === document.body) {
        markerButtons.current.get(focusRequest.speakerId)?.focus();
      }
      clearFocusRequest();
    }
  }, [focusRequest, clearFocusRequest]);

  usePageTitle(
    notFound
      ? intl.formatMessage({ id: 'rooms.detail.titleNotFound' })
      : room
        ? intl.formatMessage({ id: 'rooms.plan.documentTitle' }, { name: room.name })
        : intl.formatMessage({ id: 'rooms.plan.titleLoading' }),
  );

  // After a save or delete, focus moves to an element that replaced the one that opened the dialog.
  // It waits until the dialog has left the page and the dialog's own focus restore has run, so the
  // restore to the vanished trigger cannot win the race (C4.16 review D-1).
  useEffect(() => {
    if (pendingFocus === null || isSizing || isDeleting) {
      return;
    }
    const target = pendingFocus === 'size' ? sizeButtonRef : createButtonRef;
    return focusAfterDialogs(() => {
      setPendingFocus(null);
      return target.current;
    });
  }, [pendingFocus, isSizing, isDeleting]);

  const { focusSoon } = useFocusHelpers();
  const focusLater = (target: () => HTMLElement | null | undefined) =>
    focusSoon(() => (notFound ? mainHeading() : target()));
  const menuButton = (speakerId: string) => () =>
    document.querySelector<HTMLElement>(`[data-plan-menu="${speakerId}"]`);

  // The dialogs stay mounted at one position, so they survive the page turning into "Page not found".
  const sizeDialog = room ? (
    <RoomPlanSizeDialog
      room={room}
      plan={plan}
      isOpen={isSizing}
      isGone={notFound}
      onClose={() => {
        setIsSizing(false);
        focusLater(() => (plan ? sizeButtonRef.current : createButtonRef.current));
      }}
      onSaved={(saved, { created, cleared }) => {
        resource.setData({ room: { ...room, hasPlan: true }, plan: saved, planError: null });
        setDeletedElsewhere(false);
        setIsSizing(false);
        addToast({
          variant: 'success',
          title: intl.formatMessage(
            { id: created ? 'rooms.plan.createdToast' : 'rooms.plan.resizedToast' },
            { name: room.name, cleared },
          ),
        });
        // After a create the Change size button is new: the focus goes to it.
        setPendingFocus('size');
      }}
      onDeletePlan={() => {
        setIsSizing(false);
        setIsDeleting(true);
      }}
      onGone={() => setGone(true)}
      onReload={resource.refresh}
    />
  ) : null;
  const deleteDialog = room ? (
    <RoomPlanDeleteDialog
      room={room}
      placedCount={positions.size}
      isOpen={isDeleting}
      isGone={notFound}
      onClose={() => {
        setIsDeleting(false);
        setPendingFocus('size');
      }}
      onDeleted={() => {
        held.current = null;
        resource.setData({ room: { ...room, hasPlan: false }, plan: null, planError: null });
        setDeletedElsewhere(false);
        setIsDeleting(false);
        addToast({
          variant: 'success',
          title: intl.formatMessage({ id: 'rooms.plan.deletedToast' }, { name: room.name }),
        });
        setPendingFocus('create');
      }}
      onGone={() => setGone(true)}
      onReload={resource.refresh}
    />
  ) : null;

  if (notFound) {
    return (
      <>
        <MissingPlanRoom />
        {sizeDialog}
        {deleteDialog}
      </>
    );
  }

  if (!view || !room || !me) {
    // Never data of another room: the page is keyed by the room id (M9).
    return (
      <div className={styles.stack}>
        <PageHeader title={intl.formatMessage({ id: 'rooms.plan.title' })} />
        {state.status === 'error' ? (
          <ErrorAlert error={state.error} onRetry={resource.retry} />
        ) : (
          <SkeletonList
            statusText={intl.formatMessage({ id: 'rooms.plan.loading' })}
            slowMessage={intl.formatMessage({ id: 'rooms.plan.slowLoading' })}
            rows={2}
            onRetry={resource.retry}
          />
        )}
      </div>
    );
  }

  const canManage = room.rights.manage;
  const hasPlan = plan !== null;
  const movable = hasPlan && room.members.some((member) => canPlace(member.id));

  /** What stands on the floor: the server's positions, and where a held or unsaved marker is now. */
  const markers: FloorMarker[] = [];
  for (const member of room.members) {
    const away = moves.shown.get(member.id);
    const point = away?.point ?? positions.get(member.id);
    if (point) {
      markers.push({ member, point, state: away?.state, mark: playback?.get(member.id), canMove: canPlace(member.id) });
    }
  }
  const unplaced: SpeakerRef[] = room.members.filter(
    (member) => !positions.has(member.id) && !moves.savingIds.has(member.id) && canPlace(member.id),
  );
  const controls: FloorControls | null = movable
    ? {
        selectedId: moves.selectedId,
        controlProps: moves.controlProps,
        onFloorClick: moves.onFloorClick,
        onFloorMouseDown: moves.onFloorMouseDown,
        markerRef: (speakerId) => (element) => {
          if (element) {
            markerButtons.current.set(speakerId, element);
          } else {
            markerButtons.current.delete(speakerId);
          }
        },
        helpId: floorHelpId,
      }
    : null;
  const selected = room.members.find((member) => member.id === moves.selectedId);
  const elsewhere = room.members.find((member) => member.id === moves.movedElsewhere);

  const openExact = (member: SpeakerRef) => {
    setExact({ speakerId: member.id, name: member.name, initial: positions.get(member.id) ?? null });
  };
  const menuFor = (member: SpeakerRef, position: PlanPoint | null): SettingRowProps['menu'] => {
    if (!hasPlan || !canPlace(member.id)) {
      return undefined;
    }
    return {
      label: intl.formatMessage({ id: 'rooms.detail.speakerMenu' }, { name: member.name }),
      triggerProps: { 'data-plan-menu': member.id },
      isDisabled: moves.clearing.has(member.id) || moves.savingIds.has(member.id),
      items: [
        { id: 'exact', label: intl.formatMessage({ id: 'rooms.plan.exactPosition' }) },
        ...(position ? [{ id: 'clear', label: intl.formatMessage({ id: 'rooms.plan.clearPosition' }) }] : []),
      ],
      onAction: (id) => {
        if (id === 'exact') {
          openExact(member);
        } else {
          moves.clear(member.id);
          focusSoon(menuButton(member.id));
        }
      },
    };
  };

  return (
    <>
      <div className={styles.stack}>
        <PageHeader
          back={{ to: `/rooms/${room.id}`, label: room.name }}
          title={intl.formatMessage({ id: 'rooms.plan.title' })}
          subtitle={room.name}
          action={
            canManage && hasPlan ? (
              <Button ref={sizeButtonRef} variant="secondary" onPress={() => setIsSizing(true)}>
                {intl.formatMessage({ id: 'rooms.plan.changeSize' })}
              </Button>
            ) : undefined
          }
        />
        {live.failure ? (
          <ErrorAlert error={live.failure} onRetry={live.retry} />
        ) : null}
        {deletedElsewhere && !hasPlan ? (
          <Alert
            variant="info"
            title={intl.formatMessage({ id: 'rooms.plan.deletedElsewhere' }, { name: room.name })}
          />
        ) : null}

        {canManage && hasPlan && speakers.state.status === 'error' ? (
          <Alert
            variant="danger"
            title={intl.formatMessage({ id: 'rooms.plan.controlsFailed' })}
            body={apiErrorTexts(intl, speakers.state.error).message}
            details={apiErrorTexts(intl, speakers.state.error).detailsText ?? undefined}
            action={{ label: retryLabel, onPress: speakers.retry }}
          />
        ) : null}
        {hasPlan || view.planError ? (
          <div className={styles.panes}>
            <SectionPane
              aria-label={intl.formatMessage({ id: 'rooms.plan.heading' })}
              lit={place.light}
              low={place.low}
            >
              {view.planError ? (
                <ErrorAlert error={view.planError} onRetry={() => void resource.refresh()} />
              ) : null}
              {plan ? (
                <>
                  <RoomPlanFloor
                    roomName={room.name}
                    plan={plan}
                    markers={markers}
                    placedCount={positions.size}
                    memberCount={room.members.length}
                    floorRef={floorRef}
                    controls={controls}
                  />
                  {controls ? (
                    <p id={floorHelpId} className={vhStyles.visuallyHidden}>
                      {intl.formatMessage({ id: 'rooms.plan.help' })}
                    </p>
                  ) : null}
                  {controls ? (
                    <div className={styles.foot}>
                      <p role="status" className={styles.status}>
                        {moves.status}
                      </p>
                      {moves.undo ? (
                        <Button variant="secondary" onPress={moves.undoLast}>
                          {intl.formatMessage({ id: 'rooms.plan.undo' })}
                        </Button>
                      ) : null}
                    </div>
                  ) : null}
                  {elsewhere ? (
                    <Alert
                      variant="warning"
                      title={intl.formatMessage({ id: 'rooms.plan.placing.movedElsewhere' }, { name: elsewhere.name })}
                    />
                  ) : selected ? (
                    <p className={styles.hint}>
                      {intl.formatMessage({ id: 'rooms.plan.hint' }, { name: selected.name })}
                    </p>
                  ) : null}
                  {controls ? (
                    <RoomPlanTray
                      speakers={unplaced}
                      controls={controls}
                      heldId={moves.heldId}
                    />
                  ) : null}
                </>
              ) : null}
            </SectionPane>
            <RoomPlanSpeakerList
              roomId={room.id}
              roomName={room.name}
              members={room.members}
              positions={positions}
              playback={playback}
              menuFor={menuFor}
            />
          </div>
        ) : (
          <section aria-label={intl.formatMessage({ id: 'rooms.plan.heading' })}>
            <EmptyState
              title={intl.formatMessage({ id: 'rooms.plan.empty' }, { name: room.name })}
              body={canManage ? intl.formatMessage({ id: 'rooms.plan.emptyBody' }) : undefined}
              action={
                canManage ? (
                  <Button ref={createButtonRef} variant="primary" onPress={() => setIsSizing(true)}>
                    {intl.formatMessage({ id: 'rooms.plan.create' })}
                  </Button>
                ) : undefined
              }
            />
          </section>
        )}
      </div>
      {sizeDialog}
      {deleteDialog}
      {plan ? (
        <RoomPlanPositionDialog
          isOpen={exact !== null}
          speakerName={exact?.name ?? ''}
          plan={plan}
          initial={exact?.initial ?? null}
          onSave={async (point) => {
            if (!exact) {
              return { ok: true };
            }
            const outcome = await moves.saveExact(exact.speakerId, point);
            if (outcome.ok) {
              setExact(null);
              focusSoon(menuButton(exact.speakerId));
            }
            return outcome;
          }}
          onClose={() => {
            const id = exact?.speakerId;
            setExact(null);
            if (id) {
              focusSoon(menuButton(id));
            }
          }}
        />
      ) : null}
    </>
  );
}
