/** Where the handles of the chosen room lie on the picture (pure functions). */
import { WALL } from './meshes';
import type { PlacedRoom } from './packing';
import { HANDLES } from './snapping';

type ToStage = (point: readonly [number, number, number]) => { readonly x: number; readonly y: number };

/** A handle takes a finger of this size. */
export const HANDLE_PX = 44;
/**
 * Around a room shorter than this on the screen, what a finger takes moves out, so that no two lie over each other and
 * the middle of the room stays free to take. The dot stays on its wall or corner and takes one too.
 */
const SHORT_PX = 2 * HANDLE_PX;
/** A side shorter than this has no space for a dot between those of its corners. */
const CORNERS_ONLY_PX = 52;

export interface HandlePoint {
  readonly x: number;
  readonly y: number;
  /** From there to the wall or the corner, where the dot lies. */
  readonly dot: { readonly x: number; readonly y: number };
  readonly cursor: 'ew-resize' | 'ns-resize' | 'nwse-resize' | 'nesw-resize';
}

/** The cursor for a way over the screen, by eighths of a turn from the right towards the bottom. */
const CURSORS = ['ew-resize', 'nwse-resize', 'ns-resize', 'nesw-resize'] as const;

/** One for each of `HANDLES`, on its wall or corner; null for one in the middle of a side that is short on the screen. */
export function handlePoints({ x, z, width, depth }: PlacedRoom, height: number, toStage: ToStage): readonly (HandlePoint | null)[] {
  const [halfX, halfZ] = [width / 2 + WALL.thickness / 2, depth / 2 + WALL.thickness / 2];
  const at = (a: number, b: number) => toStage([x + a * halfX, height, z + b * halfZ]);
  /** The way along an axis of the house over the screen, and how far a handle goes out along it. */
  const axis = (a: number, b: number) => {
    const [low, high] = [at(-a, -b), at(a, b)];
    const [dx, dy] = [high.x - low.x, high.y - low.y];
    const long = Math.max(1e-6, Math.hypot(dx, dy));
    return { x: dx / long, y: dy / long, isShort: long < CORNERS_ONLY_PX, out: Math.max(0, (SHORT_PX - long) / 2) };
  };
  const [along, deep] = [axis(1, 0), axis(0, 1)];
  return HANDLES.map((handle) => {
    if ((handle.x === 0 && along.isShort) || (handle.z === 0 && deep.isShort)) return null;
    const point = at(handle.x, handle.z);
    const way = { x: along.x * handle.x + deep.x * handle.z, y: along.y * handle.x + deep.y * handle.z };
    const out = {
      x: along.x * handle.x * along.out + deep.x * handle.z * deep.out,
      y: along.y * handle.x * along.out + deep.y * handle.z * deep.out,
    };
    return {
      x: point.x + out.x,
      y: point.y + out.y,
      dot: { x: -out.x, y: -out.y },
      cursor: CURSORS[((Math.round(Math.atan2(way.y, way.x) / (Math.PI / 4)) % 4) + 4) % 4]!,
    };
  });
}
