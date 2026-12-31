import { exceedsDragThreshold } from './planGeometry';
import type { HouseView } from './HouseView';
import { HANDLES, type Handle } from './snapping';
import type { Point } from './useRoomInHand';


/** What lies on the picture to be taken: a wall or a corner of the chosen room, or a speaker. */
export type Grip = { readonly handle: Handle } | { readonly speaker: string };

const GRIPS = '[data-handle], [data-speaker-grip]';

/** The grip a finger went down on; where two lie over each other, the one whose middle is nearer. */
function gripAt(box: HTMLElement, event: PointerEvent): Grip | undefined {
  const hit = (event.target as Element).closest<HTMLElement>(GRIPS);
  if (!hit) return undefined;
  const away = (element: HTMLElement) => {
    const { left, top, width, height } = element.getBoundingClientRect();
    const [dx, dy] = [event.clientX - left - width / 2, event.clientY - top - height / 2];
    return Math.abs(dx) <= width / 2 && Math.abs(dy) <= height / 2 ? Math.hypot(dx, dy) : Infinity;
  };
  const under = [...box.querySelectorAll<HTMLElement>(GRIPS)].filter((element) => !element.hasAttribute('data-hidden'));
  const nearest = under.reduce((best, element) => (away(element) < away(best) ? element : best), hit);
  const speaker = nearest.dataset.speakerGrip;
  return speaker === undefined ? { handle: HANDLES[Number(nearest.dataset.handle)]! } : { speaker };
}

/** What one finger does while something is moved in the house: that, or the picture. */
export interface RoomFinger {
  /** The finger went down there, perhaps on something to take (`grip`), and moves now; true: it has something. */
  readonly take: (at: Point, grip: Grip | undefined) => boolean;
  /** A way that takes nothing turns the picture, it does not move it. */
  readonly turns?: boolean;
  /** The next finger on free floor draws a room. */
  readonly isDrawing: () => boolean;
  readonly carry: (at: Point) => void;
  /** Null: the way was taken back. */
  readonly drop: (at: Point | null) => void;
}

/**
 * One finger or the mouse turns, or moves things while the house is edited (`rooms`); two move and zoom, the wheel zooms,
 * a tap chooses. All points are pixels of the picture. Returns how to stop.
 */
export function followFingers(box: HTMLElement, view: HouseView, onTap: (hit: ReturnType<HouseView['hit']>, at: Point, grip?: Grip) => void, rooms?: RoomFinger): () => void {
  const fingers = new Map<number, Point>();
  /** Mouse, finger or pen, by pointer. */
  const kinds = new Map<number, string>();
  let start: Point | null = null;
  let isDrag = false;
  let hasRoom = false;
  let grip: Grip | undefined;
  const at = (event: MouseEvent) => {
    const { left, top } = box.getBoundingClientRect();
    return { x: event.clientX - left, y: event.clientY - top };
  };
  const pair = () => {
    const [a, b] = [...fingers.values()] as [Point, Point];
    return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, apart: Math.max(20, Math.hypot(a.x - b.x, a.y - b.y)) };
  };
  const stop = new AbortController();
  const listen = <K extends keyof HTMLElementEventMap>(type: K, run: (event: HTMLElementEventMap[K]) => void) =>
    box.addEventListener(type, run, { signal: stop.signal, passive: false });
  const reset = () => {
    box.style.cursor = '';
    hasRoom = false;
    start = null;
    grip = undefined;
  };
  listen('pointerdown', (event) => {
    if (event.button > 0 || (event.target as Element).closest('[data-carries]')) return;
    // A pointer that goes down anew, or a new first finger, shows that the ones before are up, though never said.
    if ([...kinds].some(([id, kind]) => kind === event.pointerType && (event.isPrimary || id === event.pointerId))) {
      if (hasRoom) rooms!.drop(null);
      fingers.clear();
      kinds.clear();
      reset();
    }
    // While one finger has a room, others do nothing.
    if (fingers.size === 2 || hasRoom) return;
    box.setPointerCapture(event.pointerId);
    fingers.set(event.pointerId, at(event));
    kinds.set(event.pointerId, event.pointerType);
    if (fingers.size === 1) {
      start = at(event);
      isDrag = false;
      grip = gripAt(box, event);
    } else {
      isDrag = true;
    }
  });
  listen('pointermove', (event) => {
    const before = fingers.get(event.pointerId);
    const now = at(event);
    if (!before) {
      if (event.pointerType !== 'mouse') return;
      const isThing = view.hit(now.x, now.y) !== null;
      box.style.cursor = rooms?.isDrawing() ? 'crosshair' : rooms ? (isThing ? 'grab' : 'default') : isThing ? 'pointer' : 'grab';
      return;
    }
    if (fingers.size === 2) {
      const old = pair();
      fingers.set(event.pointerId, now);
      const { x, y, apart } = pair();
      view.zoom(old.apart / apart, true);
      view.pan(x - old.x, y - old.y);
      return;
    }
    // A finger is never quite still: a small way is a tap.
    if (!isDrag && start && !exceedsDragThreshold(start, now, event.pointerType === 'mouse' ? 4 : 9)) return;
    if (!isDrag) {
      box.style.cursor = 'grabbing';
      hasRoom = rooms !== undefined && start !== null && rooms.take(start, grip);
    }
    if (hasRoom) rooms!.carry(now);
    else if (isDrag && rooms && !rooms.turns) view.pan(now.x - before.x, now.y - before.y);
    else if (isDrag) view.turn((before.x - now.x) * 0.0062, (now.y - before.y) * 0.0045, true);
    isDrag = true;
    fingers.set(event.pointerId, now);
  });
  const lift = (event: PointerEvent, isTap: boolean) => {
    kinds.delete(event.pointerId);
    if (!fingers.delete(event.pointerId) || fingers.size > 0) return;
    box.style.cursor = '';
    if (hasRoom) rooms!.drop(isTap ? at(event) : null);
    // A tap on a handle leaves its room chosen.
    else if (!isDrag && isTap && !(grip && 'handle' in grip)) onTap(view.hit(at(event).x, at(event).y), at(event), grip);
    reset();
  };
  listen('pointerup', (event) => lift(event, true));
  listen('pointercancel', (event) => lift(event, false));
  listen('lostpointercapture', (event) => lift(event, false));
  listen('wheel', (event) => {
    const lines = event.deltaMode === WheelEvent.DOM_DELTA_LINE ? 24 : 1;
    // At its limit the wheel belongs to the page again.
    if (view.zoom(Math.exp(Math.max(-120, Math.min(120, event.deltaY * lines)) * 0.0016), true)) event.preventDefault();
  });
  return () => {
    stop.abort();
    box.style.cursor = '';
  };
}
