import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
} from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Room, type RoomPlan } from '../../api';
import { catalogueMessage, catalogueRecovery, apiErrorTexts, type NormalizedApiError } from '../../errors';
import type { RefreshResult } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import { useLateNotice } from '../shared/useLateNotice';
import {
  clampToPlan,
  clientToPlan,
  edgeText,
  exceedsDragThreshold,
  isInside,
  planCentre,
  stepByKey,
  type PlanPoint,
} from './planGeometry';
import { positionText, sizeSentence } from './planUnits';
import type { PositionSaveOutcome } from './RoomPlanPositionDialog';

/** The slice of the page's held data the moves need. */
export interface MovesView {
  readonly room: Room;
  readonly plan: RoomPlan | null;
  readonly planError: NormalizedApiError | null;
}

/** A press that moves more than this many pixels is a drag; less is a tap (FEAT-163, RP-14). */
export const PLAN_DRAG_PX = 6;

const ANNOUNCE_DELAY_MS = 500;

/** A marker that is not where the server has it: held, being moved by keys, or on its way. */
export interface Shown {
  readonly point: PlanPoint;
  readonly state: 'held' | 'keys' | 'saving';
}

/** What the last change can be turned back to (Undo): the position before it, or none for a first placing. */
interface Undoable {
  readonly speakerId: string;
  readonly name: string;
  readonly previous: PlanPoint | null;
}

/** A speaker the user has in hand: where it is now, and what the plan said when the move began. */
interface HeldSpeaker {
  readonly speakerId: string;
  readonly name: string;
  readonly point: PlanPoint;
  /** The saved position when the move began; a change that is not this user's is "someone else moved it". */
  readonly saved: PlanPoint | null;
  readonly elsewhere: boolean;
  /** A drag out of the tray is only a marker while the pointer is over the plan. */
  readonly onPlan: boolean;
}

/** A pointer that is down on a marker or a chip. Only this one counts until it is up; other fingers do nothing. */
interface Press {
  readonly pointerId: number;
  readonly pointerType: string;
  readonly speakerId: string;
}

/**
 * What the user is doing, one thing at a time. A finished move becomes a request, and those are counted for
 * each speaker on their own (`busy`), so one speaker can be moved while another is being saved.
 *
 * - `keys`: arrow keys have moved a marker; Enter or leaving it saves, Escape goes back.
 * - `pressing`: down and not yet a drag. `keys` holds the steps that were waiting; a mere tap keeps them.
 * - `dragging`: beyond the threshold.
 * - `spent`: the drag is over, but its pointer is still down or its click still to come. Neither does anything.
 */
type Move =
  | { readonly kind: 'idle' }
  | { readonly kind: 'keys'; readonly held: HeldSpeaker }
  | (Press & { readonly kind: 'pressing'; readonly from: PlanPoint; readonly keys: HeldSpeaker | null })
  | (Press & { readonly kind: 'dragging'; readonly held: HeldSpeaker })
  | (Press & { readonly kind: 'spent' });

const IDLE: Move = { kind: 'idle' };

function heldIn(move: Move): HeldSpeaker | null {
  return move.kind === 'keys' || move.kind === 'dragging' ? move.held : move.kind === 'pressing' ? move.keys : null;
}

function withHeld(move: Move, held: HeldSpeaker): Move {
  return move.kind === 'keys' || move.kind === 'dragging'
    ? { ...move, held }
    : move.kind === 'pressing'
      ? { ...move, keys: held }
      : move;
}

/** The pointer that is down, or whose click is still to come. */
function pressIn(move: Move): Press | null {
  return move.kind === 'idle' || move.kind === 'keys' ? null : move;
}

type SaveVia = 'drag' | 'tap' | 'keys' | 'exact' | 'undo';

/** How a change went. `sent` is false when there was nothing to send; `final` when trying again is no use. */
type ChangeOutcome =
  | { readonly ok: true; readonly sent: boolean }
  | (Extract<PositionSaveOutcome, { ok: false }> & { readonly final: boolean });
const NOTHING_SENT: ChangeOutcome = { ok: true, sent: false };

export interface UsePlanMovesOptions {
  readonly view: MovesView | null;
  /** The positions of members as the server has them. */
  readonly positions: ReadonlyMap<string, PlanPoint>;
  readonly setData: (view: MovesView) => void;
  readonly refresh: () => Promise<RefreshResult<MovesView>>;
  readonly refreshSpeakers: () => Promise<unknown>;
  /** The caller may move this speaker now (RP-6). */
  readonly canMove: (speakerId: string) => boolean;
  /** The floor the markers lie on: the pointer is turned into centimetres through its box. */
  readonly floorRef: RefObject<HTMLElement | null>;
}

function samePoint(a: PlanPoint | null, b: PlanPoint | null): boolean {
  return a === b || (a !== null && b !== null && a.x === b.x && a.y === b.y);
}

const ARROWS = new Set(['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown']);

/**
 * Moving speakers on the plan (FEAT-163, RP-12 to RP-20): a drag beyond 6 px moves a marker and saves on
 * release, a tap selects it, and a tap on the plan then puts the selected speaker there. Arrow keys on a
 * selected marker collect steps, saved by Enter or when focus leaves; Escape goes back. Each speaker is its
 * own request, one at a time: what is asked for meanwhile waits, and only the newest is sent. The marker shows "saving" until the answer; a failure puts it back where the server has it,
 * with a toast. The last change can be undone. Nothing on screen changes from an event alone: the page's
 * re-reads drive the concurrent-change rules (RP-19, RP-20).
 */
export function useRoomPlanMoves({ view, positions, setData, refresh, refreshSpeakers, canMove, floorRef }: UsePlanMovesOptions) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const late = useLateNotice();
  const [selectedId, setSelected] = useState<string | null>(null);
  /** The one move in hand. The ref is read by the handlers; only what can be seen of it is state. */
  const moveRef = useRef<Move>(IDLE);
  const [inHand, setInHand] = useState<{ readonly held: HeldSpeaker; readonly by: 'drag' | 'keys' } | null>(null);
  const [saving, setSavingState] = useState<ReadonlyMap<string, PlanPoint>>(new Map());
  const savingRef = useRef<ReadonlyMap<string, PlanPoint>>(saving);
  const [clearing, setClearing] = useState<ReadonlySet<string>>(new Set());
  /** The change that runs for a speaker, a save or a clear; it settles when the next may start. */
  const busy = useRef(new Map<string, Promise<void>>());
  /** Counts the changes asked for a speaker: one that waited and is not the newest any more is dropped. */
  const newest = useRef(new Map<string, number>());
  /** Speakers whose last request got no clear answer: the server may hold another position than the page. */
  const unsure = useRef(new Set<string>());
  const [undo, setUndo] = useState<Undoable | null>(null);
  const [status, setStatus] = useState('');
  const [focusRequest, setFocusRequest] = useState<{ speakerId: string } | null>(null);
  const announceTimer = useRef<number | undefined>(undefined);
  const viewRef = useRef(view);
  const positionsRef = useRef(positions);
  // In the commit, like the effect on a re-read below: the pointer can be let go before a passive effect runs.
  useLayoutEffect(() => {
    viewRef.current = view;
    positionsRef.current = positions;
  });
  useEffect(() => () => window.clearTimeout(announceTimer.current), []);

  const setMove = useCallback((next: Move) => {
    const before = heldIn(moveRef.current);
    const wasDrag = moveRef.current.kind === 'dragging';
    moveRef.current = next;
    const held = heldIn(next);
    const isDrag = next.kind === 'dragging';
    if (held !== before || isDrag !== wasDrag) {
      setInHand(held && { held, by: isDrag ? 'drag' : 'keys' });
    }
  }, []);
  /** Drops the move without saving. A pointer that is still down has nothing more to say, nor has its click. */
  const letGo = useCallback(() => {
    const { current } = moveRef;
    if (current.kind !== 'spent') {
      const press = pressIn(current);
      setMove(press ? { kind: 'spent', pointerId: press.pointerId, pointerType: press.pointerType, speakerId: press.speakerId } : IDLE);
    }
  }, [setMove]);
  const setSaving = useCallback((next: ReadonlyMap<string, PlanPoint>) => {
    savingRef.current = next;
    setSavingState(next);
  }, []);
  const announce = useCallback((text: string, later = false) => {
    window.clearTimeout(announceTimer.current);
    if (later) {
      announceTimer.current = window.setTimeout(() => setStatus(text), ANNOUNCE_DELAY_MS);
    } else {
      setStatus(text);
    }
  }, []);

  const nameOf = (speakerId: string) => viewRef.current?.room.members.find((m) => m.id === speakerId)?.name ?? '';

  /** Waits until nothing runs for the speaker, then takes the turn. Null: something newer was asked for meanwhile. */
  async function takeTurn(speakerId: string): Promise<(() => void) | null> {
    const turn = (newest.current.get(speakerId) ?? 0) + 1;
    newest.current.set(speakerId, turn);
    for (let running = busy.current.get(speakerId); running; running = busy.current.get(speakerId)) {
      await running;
      if (newest.current.get(speakerId) !== turn) {
        return null;
      }
    }
    let settle!: () => void;
    busy.current.set(speakerId, new Promise((resolve) => (settle = resolve)));
    return () => {
      busy.current.delete(speakerId);
      settle();
    };
  }

  /** The server and the page agree that the speaker is there: nothing to send. */
  function isAt(speakerId: string, point: PlanPoint): boolean {
    return !unsure.current.has(speakerId) && samePoint(positionsRef.current.get(speakerId) ?? null, point);
  }

  function noteAnswer(speakerId: string, error: NormalizedApiError | null) {
    if (error === null) {
      unsure.current.delete(speakerId);
    } else if (error.kind === 'network' || error.code === 'internal_error') {
      unsure.current.add(speakerId);
    }
  }

  function showSaving(speakerId: string, point: PlanPoint | null) {
    const next = new Map(savingRef.current);
    if (point) {
      next.set(speakerId, point);
    } else {
      next.delete(speakerId);
    }
    setSaving(next);
  }

  /** What the server confirmed. The refs follow at once: a change that waited starts before the next render. */
  function holdPosition(speakerId: string, point: PlanPoint | null) {
    const { current } = viewRef;
    if (!current?.plan) {
      return;
    }
    const others = current.plan.positions.filter((p) => p.speakerId !== speakerId);
    const next = {
      ...current,
      plan: { ...current.plan, positions: point ? [...others, { speakerId, x: point.x, y: point.y }] : others },
    };
    const held = new Map(positionsRef.current);
    if (point) {
      held.set(speakerId, { x: point.x, y: point.y });
    } else {
      held.delete(speakerId);
    }
    viewRef.current = next;
    positionsRef.current = held;
    if (late.isHere()) {
      setData(next);
    }
  }

  /** The pointer on the floor in plan centimetres, and whether it is over the floor. */
  function floorPoint(event: { clientX: number; clientY: number }): { point: PlanPoint; inside: boolean } | null {
    const plan = viewRef.current?.plan;
    const box = floorRef.current?.getBoundingClientRect();
    if (!plan || !box || box.width === 0 || box.height === 0) {
      return null;
    }
    const a = plan.width / box.width;
    const d = plan.height / box.height;
    const point = clientToPlan(
      { x: event.clientX, y: event.clientY },
      { a, b: 0, c: 0, d, e: -box.left * a, f: -box.top * d },
      plan,
    );
    const inside =
      event.clientX >= box.left && event.clientX <= box.right && event.clientY >= box.top && event.clientY <= box.bottom;
    return { point, inside };
  }

  /** The answer to a refused or failed request, as a toast (or the text a dialog shows). */
  async function fail(speakerId: string, point: PlanPoint, error: NormalizedApiError) {
    const name = nameOf(speakerId);
    const roomName = viewRef.current?.room.name ?? '';
    let reason: string;
    let recovery: string | undefined;
    let blocked = false;
    const final = error.code === 'not_found' || error.code === 'speaker_not_in_room';
    if (error.code === 'forbidden') {
      // The rights are read again; the controls that are no longer allowed disappear (RP-6).
      reason = intl.formatMessage({ id: 'rooms.plan.placing.forbidden' }, { speakerName: name, roomName });
      recovery = catalogueRecovery(intl, 'forbidden') ?? undefined;
      blocked = true;
      void refresh();
      void refreshSpeakers();
      void refreshMe();
    } else if (error.code === 'not_found') {
      const again = await refresh();
      const gone = again.ok && again.data.plan === null && again.data.planError === null;
      reason = gone
        ? intl.formatMessage({ id: 'rooms.plan.deletedElsewhere' }, { name: again.ok ? again.data.room.name : roomName })
        : catalogueMessage(intl, 'not_found');
      recovery = gone ? undefined : intl.formatMessage({ id: 'rooms.plan.placing.reloadPlan' });
    } else if (error.code === 'speaker_not_in_room') {
      void refresh();
      const texts = apiErrorTexts(intl, error);
      reason = texts.message;
      recovery = texts.recovery ?? undefined;
    } else if (error.code === 'validation_failed') {
      // The plan may have been resized: the text follows what the re-read shows.
      const again = await refresh();
      const plan = again.ok ? again.data.plan : null;
      reason =
        plan && !isInside(point, plan)
          ? intl.formatMessage({ id: 'rooms.plan.placing.outside' }, { size: sizeSentence(intl, plan.width, plan.height) })
          : catalogueMessage(intl, 'invalid_request');
    } else {
      const texts = apiErrorTexts(intl, error);
      reason = texts.message;
      recovery = error.kind === 'network' ? undefined : (texts.recovery ?? undefined);
      void refresh();
    }
    return { name, reason, recovery, blocked, final, details: apiErrorTexts(intl, error).detailsText ?? undefined };
  }

  function tellFailure(failure: { name: string; reason: string; recovery?: string }) {
    late.tell({
      variant: 'danger',
      title: intl.formatMessage({ id: 'rooms.plan.failed' }, { name: failure.name, reason: failure.reason }),
      ...(failure.recovery ? { body: failure.recovery } : {}),
    });
  }

  /** setRoomSpeakerPosition (RP-15, D-206). The marker follows the returned position, not the requested one. */
  async function save(speakerId: string, point: PlanPoint, via: SaveVia): Promise<ChangeOutcome> {
    const roomId = viewRef.current?.room.id;
    if (!api || !roomId) {
      return { ok: false, final: true, message: catalogueMessage(intl, 'internal_error') };
    }
    if (!busy.current.has(speakerId) && isAt(speakerId, point)) {
      return NOTHING_SENT;
    }
    showSaving(speakerId, point);
    // The chip that had the focus becomes a marker now, and a chip again when it is refused; Undo goes. Keys that
    // are saved because the user leaves the marker take no focus back.
    const keepsFocus = via === 'undo' || (via === 'keys' && !positionsRef.current.has(speakerId));
    if (keepsFocus) {
      setFocusRequest({ speakerId });
    }
    const done = await takeTurn(speakerId);
    if (!done) {
      return NOTHING_SENT;
    }
    const previous = positionsRef.current.get(speakerId) ?? null;
    // What waited was asked by the user who is signed in no more: it is not sent in the next one's name.
    if (!late.isSameUser() || isAt(speakerId, point)) {
      showSaving(speakerId, null);
      done();
      return NOTHING_SENT;
    }
    const turn = newest.current.get(speakerId);
    const result = await callApi(() =>
      api.client.PUT('/rooms/{roomId}/plan/positions/{speakerId}', {
        params: { path: { roomId, speakerId } },
        body: { x: point.x, y: point.y },
      }),
    );
    noteAnswer(speakerId, result.ok ? null : result.error);
    const name = nameOf(speakerId);
    if (result.ok) {
      holdPosition(speakerId, result.data);
    }
    const isNewest = newest.current.get(speakerId) === turn;
    if (isNewest) {
      showSaving(speakerId, null);
    }
    done();
    if (result.ok) {
      if (late.isHere()) {
        if (via !== 'undo') {
          setUndo({ speakerId, name, previous });
        }
        announce(
          intl.formatMessage(
            { id: via === 'undo' ? 'rooms.plan.undone' : 'rooms.plan.placing.placed' },
            { name, position: positionText(intl, result.data.x, result.data.y) },
          ),
        );
      }
      return { ok: true, sent: true };
    }
    if (!isNewest) {
      // A newer point is on its way; its answer is the one that counts.
      return NOTHING_SENT;
    }
    if (keepsFocus) {
      setFocusRequest({ speakerId });
    }
    const failure = await fail(speakerId, point, result.error);
    if (via !== 'exact') {
      tellFailure(failure);
    }
    return {
      ok: false,
      final: failure.final,
      message: failure.recovery ? `${failure.reason} ${failure.recovery}` : failure.reason,
      details: failure.details,
      blocked: failure.blocked,
    };
  }

  /** clearRoomSpeakerPosition (RP-17; D-206): no confirmation, Undo puts it back. */
  async function clear(speakerId: string, via: 'row' | 'undo' = 'row'): Promise<ChangeOutcome> {
    const room = viewRef.current?.room;
    if (!api || !room) {
      return NOTHING_SENT;
    }
    const done = await takeTurn(speakerId);
    if (!done) {
      return NOTHING_SENT;
    }
    showSaving(speakerId, null);
    if (!late.isSameUser()) {
      done();
      return NOTHING_SENT;
    }
    const previous = positionsRef.current.get(speakerId) ?? null;
    setClearing((current) => new Set(current).add(speakerId));
    const result = await callApi(() =>
      api.client.DELETE('/rooms/{roomId}/plan/positions/{speakerId}', {
        params: { path: { roomId: room.id, speakerId } },
      }),
    );
    noteAnswer(speakerId, result.ok ? null : result.error);
    const name = nameOf(speakerId);
    if (result.ok) {
      holdPosition(speakerId, null);
    }
    setClearing((current) => {
      const rest = new Set(current);
      rest.delete(speakerId);
      return rest;
    });
    done();
    if (!result.ok) {
      const failure = await fail(speakerId, { x: 0, y: 0 }, result.error);
      tellFailure(failure);
      return { ok: false, final: failure.final, message: failure.reason };
    }
    if (late.isHere()) {
      if (via === 'undo') {
        setFocusRequest({ speakerId });
      } else {
        setUndo(previous && { speakerId, name, previous });
      }
      announce(
        intl.formatMessage(
          { id: via === 'undo' ? 'rooms.plan.undoneNone' : 'rooms.plan.placing.cleared' },
          { name, roomName: room.name },
        ),
      );
    }
    return { ok: true, sent: true };
  }

  /** Takes the last change back (RP-17a). One that is still on its way is that change: it is waited for. */
  async function undoLast() {
    const entry = undo;
    if (!entry) {
      return;
    }
    const { speakerId } = entry;
    const waits = busy.current.has(speakerId);
    const to = waits ? (positionsRef.current.get(speakerId) ?? null) : entry.previous;
    setUndo(null);
    // The button goes; the focus stays with the speaker.
    setFocusRequest({ speakerId });
    const outcome = to ? await save(speakerId, to, 'undo') : await clear(speakerId, 'undo');
    if (outcome.ok && outcome.sent) {
      // What was on its way made its own offer, and that is the change just taken back.
      setUndo((offer) => (offer?.speakerId === speakerId ? null : offer));
    } else if (outcome.ok ? waits : !outcome.final) {
      setUndo((offer) => offer ?? entry);
    }
  }

  /** Saves the steps the arrow keys collected. */
  function commitKeys() {
    const { current } = moveRef;
    if (current.kind === 'keys') {
      setMove(IDLE);
      void save(current.held.speakerId, current.held.point, 'keys');
    }
  }

  function goBack(speakerId: string) {
    letGo();
    announce(intl.formatMessage({ id: 'rooms.plan.placing.cancelled' }, { name: nameOf(speakerId) }));
  }

  function onKeyDown(speakerId: string, event: KeyboardEvent<HTMLElement>) {
    const plan = viewRef.current?.plan;
    const move = moveRef.current;
    if (pressIn(move)) {
      return;
    }
    const current = move.kind === 'keys' && move.held.speakerId === speakerId ? move.held : null;
    if (event.key === 'Escape') {
      if (current) {
        event.preventDefault();
        event.stopPropagation();
        goBack(speakerId);
      } else if (selectedId === speakerId) {
        event.preventDefault();
        event.stopPropagation();
        setSelected(null);
      }
      return;
    }
    if (!plan || event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }
    if (event.key === 'Enter' && current) {
      event.preventDefault();
      commitKeys();
      return;
    }
    if (selectedId !== speakerId || busy.current.has(speakerId)) {
      return;
    }
    const saved = positionsRef.current.get(speakerId) ?? null;
    if (saved === null) {
      // Out of the tray by keys: an arrow puts it in the middle, where the arrows go on.
      if (ARROWS.has(event.key)) {
        event.preventDefault();
        void save(speakerId, planCentre(plan), 'keys');
      }
      return;
    }
    const from = current?.point ?? saved;
    const step = stepByKey(from, event.key, event.shiftKey, plan);
    if (!step) {
      return;
    }
    event.preventDefault();
    const name = nameOf(speakerId);
    if (samePoint(step.point, from) && step.edge) {
      announce(edgeText(intl, step.edge), true);
      return;
    }
    setMove({
      kind: 'keys',
      held: current ? { ...current, point: step.point } : { speakerId, name, point: step.point, saved, elsewhere: false, onPlan: true },
    });
    const text = intl.formatMessage(
      { id: 'rooms.plan.placing.at' },
      { name, position: positionText(intl, step.point.x, step.point.y) },
    );
    announce(step.edge ? `${text} ${edgeText(intl, step.edge)}` : text, true);
  }

  /** Focus leaving a marker saves what its keys collected; another window or tab taking it does not. */
  function onBlur(speakerId: string, event: FocusEvent<HTMLElement>) {
    if (event.currentTarget !== document.activeElement && heldIn(moveRef.current)?.speakerId === speakerId) {
      commitKeys();
    }
  }

  function onPointerDown(speakerId: string, event: PointerEvent<HTMLElement>) {
    if (event.pointerType === 'mouse' && event.button !== 0) {
      return;
    }
    if (pressIn(moveRef.current)) {
      return;
    }
    if (busy.current.has(speakerId)) {
      return;
    }
    if (heldIn(moveRef.current)?.speakerId !== speakerId) {
      // Keys that wait for Enter are saved before another move starts.
      commitKeys();
    }
    setMove({
      kind: 'pressing',
      pointerId: event.pointerId,
      pointerType: event.pointerType,
      speakerId,
      from: { x: event.clientX, y: event.clientY },
      keys: heldIn(moveRef.current),
    });
    event.currentTarget.setPointerCapture?.(event.pointerId);
  }

  function onPointerMove(event: globalThis.PointerEvent) {
    const move = moveRef.current;
    if ((move.kind !== 'pressing' && move.kind !== 'dragging') || move.pointerId !== event.pointerId) {
      return;
    }
    if (
      move.kind === 'pressing' &&
      !exceedsDragThreshold(move.from, { x: event.clientX, y: event.clientY }, PLAN_DRAG_PX)
    ) {
      return;
    }
    const where = floorPoint(event);
    if (!where) {
      return;
    }
    const { pointerId, pointerType, speakerId } = move;
    const before = heldIn(move);
    const saved = before ? before.saved : (positionsRef.current.get(speakerId) ?? null);
    setMove({
      kind: 'dragging',
      pointerId,
      pointerType,
      speakerId,
      held: {
        speakerId,
        name: nameOf(speakerId),
        point: where.point,
        saved,
        elsewhere: before?.elsewhere ?? false,
        onPlan: saved !== null || where.inside,
      },
    });
    if (move.kind === 'pressing') {
      // The floor keeps the pointer from here: a chip goes from the tray when someone else places its speaker.
      floorRef.current?.setPointerCapture?.(pointerId);
    }
  }

  function onPointerUp(event: globalThis.PointerEvent) {
    const move = moveRef.current;
    if (pressIn(move)?.pointerId !== event.pointerId) {
      return;
    }
    if (move.kind === 'pressing') {
      setMove(move.keys ? { kind: 'keys', held: move.keys } : IDLE);
      return;
    }
    letGo();
    // The click that follows a drag must not select; it comes straight after this event.
    const spent = moveRef.current;
    window.setTimeout(() => {
      if (moveRef.current === spent) {
        setMove(IDLE);
      }
    }, 0);
    if (move.kind === 'dragging' && move.held.onPlan) {
      void save(move.speakerId, move.held.point, 'drag');
    }
  }

  /** Ends a press of which neither a release nor a click will come. */
  function dropPress() {
    const move = moveRef.current;
    setMove(move.kind === 'pressing' && move.keys ? { kind: 'keys', held: move.keys } : IDLE);
  }

  /** The browser took the pointer. */
  function onPointerCancel(event: globalThis.PointerEvent) {
    if (pressIn(moveRef.current)?.pointerId === event.pointerId) {
      dropPress();
    }
  }

  /**
   * A pointer that goes down anew, or a new first finger (`isPrimary`: no other one is down), proves that the
   * press in hand has ended, though the browser never said so. A second finger is never primary.
   */
  function onAnyPointerDown(event: globalThis.PointerEvent) {
    const press = pressIn(moveRef.current);
    if (press?.pointerType === event.pointerType && (event.isPrimary || press.pointerId === event.pointerId)) {
      dropPress();
    }
  }

  /** What held the pointer is gone from the page. A drag moves it to the floor itself; that is no loss. */
  function onLostPointerCapture(event: globalThis.PointerEvent) {
    if (
      pressIn(moveRef.current)?.pointerId === event.pointerId &&
      !floorRef.current?.hasPointerCapture?.(event.pointerId)
    ) {
      letGo();
    }
  }

  /** Escape while the pointer is down, wherever the focus is: a press gives it to the marker in some browsers only. */
  function onEscape(event: globalThis.KeyboardEvent) {
    const move = moveRef.current;
    if (event.key !== 'Escape' || (move.kind !== 'pressing' && move.kind !== 'dragging')) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    goBack(move.speakerId);
    if (floorRef.current?.hasPointerCapture?.(move.pointerId)) {
      floorRef.current.releasePointerCapture(move.pointerId);
    }
  }

  // A press is followed on the window: the element it began on may go while the pointer is still down.
  const onWindow = useRef({ onAnyPointerDown, onPointerMove, onPointerUp, onPointerCancel, onLostPointerCapture, onEscape });
  useEffect(() => {
    onWindow.current = { onAnyPointerDown, onPointerMove, onPointerUp, onPointerCancel, onLostPointerCapture, onEscape };
  });
  useEffect(() => {
    const gone = new AbortController();
    const options = { capture: true, signal: gone.signal };
    window.addEventListener('pointerdown', (event) => onWindow.current.onAnyPointerDown(event), options);
    window.addEventListener('pointermove', (event) => onWindow.current.onPointerMove(event), options);
    window.addEventListener('pointerup', (event) => onWindow.current.onPointerUp(event), options);
    window.addEventListener('pointercancel', (event) => onWindow.current.onPointerCancel(event), options);
    window.addEventListener('lostpointercapture', (event) => onWindow.current.onLostPointerCapture(event), options);
    window.addEventListener('keydown', (event) => onWindow.current.onEscape(event), options);
    return () => gone.abort();
  }, []);

  /** A tap or a key press on a marker or a chip selects it, and the same again lets go. */
  function onClick(speakerId: string) {
    if (pressIn(moveRef.current)) {
      return;
    }
    if (selectedId === speakerId) {
      // Letting go is leaving the marker.
      commitKeys();
    }
    setSelected((id) => (id === speakerId ? null : speakerId));
  }

  /** A press on the plan takes no focus from a marker with unsaved steps: the tap says where it goes instead. */
  function onFloorMouseDown(event: { target: EventTarget; preventDefault: () => void }) {
    if (moveRef.current.kind === 'keys' && !(event.target as Element).closest?.('[data-plan-marker]')) {
      event.preventDefault();
    }
  }

  /** A tap on the plan puts the selected speaker there (WCAG 2.5.7: dragging is never the only way). */
  function onFloorClick(event: { clientX: number; clientY: number; target: EventTarget }) {
    const target = event.target as Element;
    if (selectedId === null || target.closest?.('[data-plan-marker]') || pressIn(moveRef.current)) {
      return;
    }
    const where = floorPoint(event);
    if (where) {
      letGo();
      void save(selectedId, where.point, 'tap');
    }
  }

  const controlProps = (speakerId: string) => ({
    'data-plan-marker': speakerId,
    onClick: () => onClick(speakerId),
    onPointerDown: (event: PointerEvent<HTMLElement>) => onPointerDown(speakerId, event),
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => onKeyDown(speakerId, event),
    onBlur: (event: FocusEvent<HTMLElement>) => onBlur(speakerId, event),
  });

  // Concurrent changes (RP-19, RP-20, E12): only re-reads change what is shown, and what the user holds is kept.
  useLayoutEffect(() => {
    if (!view) {
      return;
    }
    const { room, plan } = view;
    const member = (id: string) => room.members.some((m) => m.id === id);
    const move = moveRef.current;
    const heldId = heldIn(move)?.speakerId ?? pressIn(move)?.speakerId;
    if (heldId !== undefined && !member(heldId)) {
      letGo();
      const name = heldIn(move)?.name;
      if (name) {
        announce(intl.formatMessage({ id: 'rooms.plan.placing.leftRoom' }, { name, roomName: room.name }));
      }
    }
    setSelected((id) => (id !== null && (!member(id) || (!plan && view.planError === null)) ? null : id));
    setUndo((entry) => (entry && (!member(entry.speakerId) || (!plan && view.planError === null)) ? null : entry));
    if (!plan) {
      if (view.planError === null) {
        letGo();
      }
      return;
    }
    const current = heldIn(moveRef.current);
    if (!current) {
      return;
    }
    let next = current;
    if (!current.elsewhere && !samePoint(positions.get(current.speakerId) ?? null, current.saved)) {
      next = { ...next, elsewhere: true };
    }
    if (!isInside(current.point, plan)) {
      const inside = clampToPlan(current.point, plan);
      next = { ...next, point: inside };
      announce(
        intl.formatMessage(
          { id: 'rooms.plan.placing.movedInside' },
          {
            size: sizeSentence(intl, plan.width, plan.height),
            name: current.name,
            position: positionText(intl, inside.x, inside.y),
          },
        ),
      );
    }
    if (next !== current) {
      setMove(withHeld(moveRef.current, next));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs on each re-read of the plan
  }, [view]);

  // Losing the right to move a speaker ends the move and the selection (RP-6).
  const movable = view?.room.members.filter(({ id }) => canMove(id)).map(({ id }) => id).join() ?? '';
  useEffect(() => {
    const move = moveRef.current;
    const heldId = heldIn(move)?.speakerId ?? pressIn(move)?.speakerId;
    if (heldId !== undefined && !canMove(heldId)) {
      if (heldIn(move) && nameOf(heldId)) {
        goBack(heldId);
      } else {
        letGo();
      }
    }
    setSelected((id) => (id !== null && !canMove(id) ? null : id));
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs when the speakers that may be moved change
  }, [movable]);

  /** The markers that are not where the server has them. */
  const shown = useMemo(() => {
    const map = new Map<string, Shown>();
    for (const [speakerId, point] of saving) {
      map.set(speakerId, { point, state: 'saving' });
    }
    if (inHand?.held.onPlan) {
      const { held, by } = inHand;
      map.set(held.speakerId, { point: held.point, state: by === 'drag' ? 'held' : 'keys' });
    }
    return map;
  }, [saving, inHand]);

  return {
    selectedId,
    shown,
    savingIds: saving,
    clearing,
    status,
    undo,
    /** Someone else moved the speaker being held (RP-20). */
    movedElsewhere: inHand?.held.elsewhere ? inHand.held.speakerId : null,
    /** The speaker being dragged: a marker, or a chip out of the tray. */
    heldId: inHand?.by === 'drag' ? inHand.held.speakerId : null,
    focusRequest,
    clearFocusRequest: () => setFocusRequest(null),
    controlProps,
    onFloorClick,
    onFloorMouseDown,
    undoLast: () => void undoLast(),
    clear: (speakerId: string) => void clear(speakerId),
    saveExact: (speakerId: string, point: PlanPoint) => save(speakerId, point, 'exact'),
  };
}
