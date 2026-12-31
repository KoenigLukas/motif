/**
 * Draws the house with WebGL2 (no library: a handful of boxes needs none). It draws only when something changed:
 * a turn, a new song, the way to a room or another level. Levels stand on top of each other: the current one in colour,
 * those below in gray, and of those above only the walls, see-through. While music sounds the light on the floor moves slowly, a few pictures a
 * second. Colours come from the style sheet (`houseColours`), never from here.
 */
import {
  DISTANCE_MIN,
  eyeFor,
  floorAt,
  firstLook,
  hitAt,
  nearestTurn,
  seesAll,
  PITCH_MAX,
  PITCH_MIN,
  stackDistance,
  viewOf,
  withinLimits,
  type Eye,
  type FloorHit,
  type Ground,
  type GroundAt,
  type Hit,
  type Scene,
  type StageSize,
  type View,
} from './camera';
import type { Colour } from './houseColours';
import { CORNER_FLOATS, PLATE, plateMesh, SPEAKER, speakerMesh, WALL, wallMesh } from './meshes';
import { clamp, DEFAULT_ROOM, ROOM_GAP, type PlacedRoom, type Spot } from './packing';
import type { Guide } from './snapping';
import { FLAT_VERTEX, FLOOR_FRAGMENT, SHADE_FRAGMENT, SOLID_FRAGMENT, SOLID_VERTEX } from './shaders';

export interface HouseSpeaker extends Spot {
  readonly id: string;
  /** Null: it stands outside. */
  readonly roomId: string | null;
  /** The way it looks, in radians; 0 is the front. */
  readonly turn: number;
}

/** One storey of the house. */
export interface HouseLevel {
  /** The floor; null: what stands on none. */
  readonly id: string | null;
  readonly rooms: readonly PlacedRoom[];
  readonly speakers: readonly HouseSpeaker[];
  /** The plate they stand on. */
  readonly ground: Ground;
  /** The height of the plate. */
  readonly base: number;
}

export interface HouseModel {
  /** The lowest first, and at least one. */
  readonly levels: readonly HouseLevel[];
}

/** What a room or a speaker outside wears. */
export interface Look {
  readonly floor: Colour;
  /** The floor in the light of what plays; the cones of its speakers too. */
  readonly lit: Colour;
  readonly body: Colour;
  readonly cone: Colour;
  readonly rim: Colour;
  readonly litCone: Colour;
  readonly litBody: Colour;
  /** 0: quiet, 1: it plays, between: paused. */
  readonly play: number;
  /** It sounds now, so its light moves. */
  readonly moves: boolean;
  /** The picture on the floor: the cover, or the hills of the place. */
  readonly picture: { readonly key: string; readonly source: TexImageSource; readonly corner: number } | null;
}

export interface Scheme {
  readonly plate: Colour;
  readonly plateSide: Colour;
  readonly wall: Colour;
  readonly wallTop: Colour;
  readonly ring: Colour;
  /** How dark a shadow is, 0 to 1. */
  readonly shade: number;
}

/** A room in someone's hand: where it is held, and where it lands. */
export interface HeldRoom extends Spot {
  readonly id: string;
  /** Null: it lands nowhere. */
  readonly spot: Spot | null;
  readonly guides: readonly Guide[];
}

/** Lines that a size keeps to, and the outline of a room that is being drawn. */
export interface Marks {
  readonly guides: readonly Guide[];
  readonly box?: (Spot & { readonly width: number; readonly depth: number }) | null;
}

export type Chosen = Hit | null;

/** The level a room or speaker stands on. */
export function levelWith(model: HouseModel, chosen: Chosen): HouseLevel | undefined {
  return chosen ? model.levels.find((level) => level[chosen.kind === 'room' ? 'rooms' : 'speakers'].some(({ id }) => id === chosen.id)) : undefined;
}

export interface HouseViewOptions {
  /** After each picture: the names follow it. The level has its rooms where they are drawn, also the one that is held. */
  readonly onDraw: (view: View, level: HouseLevel) => void;
  /** The graphics are gone and do not come back. */
  readonly onLost: () => void;
}

interface Mesh {
  readonly array: WebGLVertexArrayObject;
  readonly buffer: WebGLBuffer;
  readonly count: number;
}

interface Program {
  readonly program: WebGLProgram;
  readonly at: (name: string) => WebGLUniformLocation | null;
}

interface Picture {
  readonly texture: WebGLTexture;
  readonly key: string;
  readonly corner: number;
}

/** What moves towards how a level shall stand there. */
interface ShownLevel {
  /** 1: all of it is drawn, 0: at most its walls. */
  solid: number;
  /** 0: in colour, 1: gray. */
  gray: number;
}

/** How a level is drawn in one picture. */
interface Dress {
  readonly gray: number;
  /** How much one sees of the whole, and of its walls. */
  readonly solid: number;
  readonly walls: number;
}

/** What moves towards what a room shall show. */
interface ShownHouse {
  play: number;
  away: number;
  picture: Picture | null;
}

/** A held room, or one on its way down from there. */
interface LiftedRoom extends Spot {
  readonly id: string;
  /** How far it is above its floor. */
  readonly lift: number;
}

const SUN: readonly [number, number, number] = [-0.48, 0.79, -0.38];
/** How far a wall throws its shade over the floor. */
const SUN_FALL = [(SUN[0] / SUN[1]) * WALL.height, (SUN[2] / SUN[1]) * WALL.height] as const;
/** The rooms of a level and its speakers without one. */
const standingOn = ({ rooms, speakers }: HouseLevel): readonly Ground[] =>
  [...rooms, ...speakers.flatMap(({ roomId, x, z }) => (roomId === null ? [{ x, z, width: 0.9, depth: 0.9 }] : []))];

const NOWHERE: HouseLevel = { id: null, rooms: [], speakers: [], ground: { x: 0, z: 0, width: 1, depth: 1 }, base: 0 };
const STILL: Colour = [0.5, 0.5, 0.5];
/** Not more levels than this are drawn on each side of the current one. */
const NEIGHBOURS = 2;
/** How far a gray level goes towards the colour of the plate; where music plays a tint of its light stays. */
const GRAY = 0.8;
const GRAY_PLAYING = 0.66;
/** How much one sees of the walls above. */
const GHOST = 0.13;
/** The walls above fade while the eye goes steep, before it looks through them from the top. */
const GHOST_PITCH = [1.08, 1.2] as const;
/** They also fade before the eye comes as close to them as this, in metres over their level. */
const GHOST_NEAR = [4, 8] as const;
/** While rooms are arranged: the house from almost straight above, with free floor around it, in metres and as a share of the way. */
const ARRANGE_AIR = 3;
const ARRANGE_WIDER = 1.15;
/** Moved less than this, the house still counts as standing where it was fitted. */
const PAN_PX = 24;
/** A held room is this high above its floor. */
const HELD_LIFT = 0.32;
/** Half a line of a pixel picture. */
const LINE_PX = 1.1;
/** The slow light needs no more pictures than this. */
const SLOW_FRAME_MS = 66;
/** The largest picture taken from a cover. */
const PICTURE_PX = 512;

/** Where the eye turns to while something is arranged: the way asked for, or else the nearest quarter turn, by the short way. */
const arrangingYaw = (wanted: number | undefined, now: number) =>
  wanted === undefined ? Math.round(now / (Math.PI / 2)) * (Math.PI / 2) : nearestTurn(wanted, now);

/** Free floor of the usual size in front of these. */
function roomInFront(things: readonly (Spot & { readonly width: number; readonly depth: number })[]) {
  const left = Math.min(...things.map(({ x, width }) => x - width / 2));
  const right = Math.max(...things.map(({ x, width }) => x + width / 2));
  const front = Math.max(...things.map(({ z, depth }) => z + depth / 2));
  return { x: (left + right) / 2, z: front + ROOM_GAP + DEFAULT_ROOM.depth / 2, ...DEFAULT_ROOM };
}

/** 0 at `from`, 1 at `to`. */
const ramp = (value: number, [from, to]: readonly [number, number]) => Math.min(1, Math.max(0, (value - from) / (to - from)));

const mixed = (from: Colour, to: Colour, share: number): Colour => [0, 1, 2].map((i) => from[i]! + (to[i]! - from[i]!) * share) as [number, number, number];

/** Its lightness alone. */
const grayOf = ([r, g, b]: Colour): Colour => {
  const light = 0.21 * r + 0.72 * g + 0.07 * b;
  return [light, light, light];
};

export class HouseView {
  readonly #canvas: HTMLCanvasElement;
  readonly #gl: WebGL2RenderingContext;
  readonly #options: HouseViewOptions;
  #solid!: Program;
  #floor!: Program;
  #shade!: Program;
  #flat!: Mesh;
  #speaker!: Mesh;
  #plates = new Map<string | null, Mesh>();
  #blank!: WebGLTexture;
  #walls = new Map<string, Mesh>();
  #pictures = new Map<string, Picture>();
  #model: HouseModel = { levels: [NOWHERE] };
  #levelId: string | null = null;
  #levels = new Map<string | null, ShownLevel>();
  /** 1: the walls above may be seen, 0: a room is open. */
  #ghosts = 1;
  #looks = new Map<string, Look>();
  #sounding: ReadonlySet<string> = new Set();
  #shown = new Map<string, ShownHouse>();
  #scheme: Scheme = { plate: STILL, plateSide: STILL, wall: STILL, wallTop: STILL, ring: STILL, shade: 0.2 };
  #chosen: Chosen = null;
  /** While rooms are arranged: the eye from before, to go back to. */
  #before: { readonly levelId: string | null; readonly eye: Eye; readonly isMoved: boolean; readonly yaw: number | undefined } | null = null;
  #held: HeldRoom | null = null;
  #heldSpeaker: (Spot & { readonly id: string }) | null = null;
  /** What covers the stage changed while a speaker was held: it counts once the speaker is let go. */
  #stageDue: StageSize | null = null;
  #isRoomToDraw = false;
  #marks: Marks | null = null;
  #lifted: LiftedRoom | null = null;
  #pickedId: string | null = null;
  #stage: StageSize = { width: 1, height: 1, covered: 0, above: 0, beside: 0 };
  #ratio = 1;
  #eye: Eye = { x: 0, y: 0, z: 0, yaw: 0.4, pitch: 0.8, distance: 30 };
  #goal: Eye = this.#eye;
  #farthest = 60;
  /** Someone went closer or moved the house: until it is all in sight again, the eye stays there. */
  #isMoved = false;
  /** How much further away than needed someone went: 1 or more. */
  #away = 1;
  /** Someone went back from what is chosen until the whole level was in sight. */
  #isOverview = false;
  /** Where the eye stood after it was fitted last. */
  #fitted: Eye | null = null;
  /** The eye that sees the whole level. */
  #whole: Eye | null = null;
  #hasStood = false;
  #rug = 0;
  #still = false;
  #frame = 0;
  #timer = 0;
  #last = 0;
  #time = 0;
  #isLost = false;
  #isGone = false;

  /** Throws where WebGL2 is missing. */
  constructor(canvas: HTMLCanvasElement, options: HouseViewOptions) {
    this.#canvas = canvas;
    this.#options = options;
    const gl = canvas.getContext('webgl2', { alpha: true, antialias: true, premultipliedAlpha: true, powerPreference: 'low-power' });
    if (!gl) throw new Error('WebGL2 is not available.');
    this.#gl = gl;
    this.#build();
    canvas.addEventListener('webglcontextlost', this.#onLost);
    canvas.addEventListener('webglcontextrestored', this.#onRestored);
    document.addEventListener('visibilitychange', this.#onVisible);
  }

  dispose(): void {
    this.#isGone = true;
    this.#rest();
    this.#canvas.removeEventListener('webglcontextlost', this.#onLost);
    this.#canvas.removeEventListener('webglcontextrestored', this.#onRestored);
    document.removeEventListener('visibilitychange', this.#onVisible);
    const gl = this.#gl;
    for (const mesh of [this.#flat, this.#speaker, ...this.#plates.values(), ...this.#walls.values()]) this.#drop(mesh);
    for (const { texture } of this.#pictures.values()) gl.deleteTexture(texture);
    gl.deleteTexture(this.#blank);
    for (const { program } of [this.#solid, this.#floor, this.#shade]) gl.deleteProgram(program);
    // A browser keeps few contexts: this one is given back at once.
    gl.getExtension('WEBGL_lose_context')?.loseContext();
  }

  /** The state of the slow light and the ways of the eye: with less motion everything is there at once. */
  setStill(still: boolean): void {
    this.#still = still;
    this.draw();
  }

  setModel(model: HouseModel): void {
    const before = this.#level();
    this.#model = model;
    // Another height of the levels moves the house, not the eye within it. A level that is gone is left on the usual way.
    const { id, base } = this.#level();
    const lift = id === before.id ? base - before.base : 0;
    this.#eye = { ...this.#eye, y: this.#eye.y + lift };
    this.#goal = { ...this.#goal, y: this.#goal.y + lift };
    this.#buildModel();
    // Under one's hands the picture stays.
    this.#fit(this.#isMoved || (this.#before !== null && id === before.id));
    this.draw();
  }

  /** What is arranged stays under one's hands; once they are empty, what reaches out of the picture is fitted into it again. */
  refit(): void {
    if (this.#isMoved || !this.#hasStood) return;
    const { base, rooms } = this.#level();
    const chosen = this.#chosen;
    const shown = this.#before !== null && chosen?.kind === 'room' && !this.#isOverview ? rooms.filter(({ id }) => id === chosen.id) : this.#standing();
    if (seesAll(shown, this.#goal, this.#stage, 8, base)) return;
    this.#fit();
    this.draw();
  }

  setScheme(scheme: Scheme): void {
    this.#scheme = scheme;
    this.draw();
  }

  setLook(placeId: string, look: Look | null): void {
    if (look) this.#looks.set(placeId, look);
    else this.#looks.delete(placeId);
    if (!this.#isLost) this.#takePictures();
    this.draw();
  }

  /** The speakers that are heard now. */
  setSounding(ids: ReadonlySet<string>): void {
    this.#sounding = ids;
    this.draw();
  }

  setStage(stage: StageSize, pixelRatio: number): void {
    const isResized = stage.width !== this.#stage.width || stage.height !== this.#stage.height;
    // Moving the picture under a finger would put the speaker elsewhere than the finger does.
    this.#stageDue = this.#heldSpeaker && !isResized ? stage : null;
    if (this.#stageDue) return;
    const isNew = isResized || stage.covered !== this.#stage.covered || stage.above !== this.#stage.above || stage.beside !== this.#stage.beside;
    // Twice as fine is enough; finer only costs battery.
    this.#ratio = Math.min(2, Math.max(1, pixelRatio));
    const [width, height] = [Math.round(stage.width * this.#ratio), Math.round(stage.height * this.#ratio)];
    if (this.#canvas.width !== width) this.#canvas.width = width;
    if (this.#canvas.height !== height) this.#canvas.height = height;
    this.#stage = stage;
    if (isNew) this.#fit();
    this.draw();
  }

  /** Travels to another level; the angle stays. */
  setLevel(id: string | null): void {
    if (this.#levelId === id) return;
    this.#levelId = id;
    this.#isMoved = false;
    this.#away = 1;
    this.#fit();
    this.draw();
  }

  /** Goes to the room or speaker, on its level, or back to the whole level. */
  choose(chosen: Chosen): void {
    this.#chosen = chosen;
    const level = levelWith(this.#model, chosen);
    if (level) this.#levelId = level.id;
    this.#isOverview = false;
    this.#isMoved = false;
    this.#away = 1;
    this.#fit();
    this.draw();
  }

  /**
   * The eye goes almost straight above the level or the chosen room, to the nearest quarter turn or to `yaw`, and comes
   * back to where it was.
   */
  setArranging(isOn: boolean, yaw?: number): void {
    if (isOn === (this.#before !== null)) return;
    const { id, base } = this.#level();
    this.#away = 1;
    if (isOn) {
      this.#before = { levelId: id, eye: this.#goal, isMoved: this.#isMoved, yaw };
      this.#goal = { ...this.#goal, yaw: arrangingYaw(yaw, this.#goal.yaw), pitch: PITCH_MAX };
      this.#isMoved = false;
    } else {
      const { levelId, eye, isMoved } = this.#before!;
      this.#before = null;
      this.#pickedId = null;
      this.#marks = null;
      this.#isRoomToDraw = false;
      this.#isMoved = isMoved && levelId === id;
      this.#goal = this.#isMoved ? { ...eye, y: base } : { ...this.#goal, yaw: eye.yaw, pitch: eye.pitch };
    }
    this.#fit();
    this.draw();
  }

  /** The room in someone's hand follows at once; null: it settles where the model has it. */
  hold(held: HeldRoom | null): void {
    this.#held = held;
    if (held) this.#lifted = { id: held.id, x: held.x, z: held.z, lift: this.#lifted?.id === held.id ? this.#lifted.lift : 0 };
    this.draw();
  }

  /** The speaker in someone's hand stands there at once; null: where the model has it. */
  holdSpeaker(held: (Spot & { readonly id: string }) | null): void {
    this.#heldSpeaker = held;
    if (!held && this.#stageDue) this.setStage(this.#stageDue, this.#ratio);
    else this.draw();
  }

  /** While a room is drawn: the picture steps back, so that one of the usual size fits in front of the others. */
  setRoomToDraw(isOn: boolean): void {
    if (isOn === this.#isRoomToDraw) return;
    this.#isRoomToDraw = isOn;
    if (!isOn) return;
    this.#isMoved = false;
    this.#away = 1;
    this.#fit();
    this.draw();
  }

  setMarks(marks: Marks | null): void {
    this.#marks = marks;
    this.draw();
  }

  /** The room with an outline. */
  setPicked(id: string | null): void {
    this.#pickedId = id;
    this.draw();
  }

  /** The point of the current floor under a point of the picture; null: it is the sky. */
  floorPoint(at: { readonly x: number; readonly y: number }): Spot | null {
    return floorAt(at, viewOf(this.#eye, this.#stage), this.#level().base);
  }

  /** The pixels of a metre there. */
  metreAt({ x, z }: Spot): number {
    return viewOf(this.#eye, this.#stage).toStage([x, this.#level().base, z]).scale;
  }

  /** The way the eye is turned, in radians. */
  yaw(): number {
    return this.#goal.yaw;
  }

  hit(x: number, y: number): Hit | FloorHit | null {
    const level = this.#level();
    const neighbours = this.#model.levels.filter((other) => other !== level && (other.base < level.base ? this.#isDrawn(other) : this.#ghostOf(other) > GHOST / 2));
    const scene: Scene = { ...level, neighbours, wall: WALL, speakerHeight: SPEAKER.height };
    const open = this.#openRoom();
    const meant = new Set(level.speakers.filter(({ roomId }) => roomId === null || roomId === open).map(({ id }) => id));
    return hitAt({ x, y }, viewOf(this.#eye, this.#stage), scene, (id) => meant.has(id));
  }

  /**
   * Turns by radians; under a finger the house follows at once, from a button it takes its time. From every side it
   * needs another distance, so it is fitted anew unless someone went closer.
   */
  turn(yaw: number, pitch: number, isDrag: boolean): void {
    this.#goal = { ...this.#goal, yaw: this.#goal.yaw + yaw, pitch: clamp(this.#goal.pitch + pitch, PITCH_MIN, PITCH_MAX) };
    this.#fit();
    this.#follow(isDrag);
  }

  /** Closer for a factor below 1. The way back leads to the whole house again. False: it is at its limit already. */
  zoom(factor: number, isDrag: boolean): boolean {
    const [before, whole] = [this.#goal, this.#whole];
    if (whole && factor > 1) {
      const distance = Math.min(this.#farthest, before.distance * factor);
      if (distance >= whole.distance * 0.999) {
        this.#isOverview = true;
        this.#isMoved = false;
        this.#away = Math.max(1, distance / whole.distance);
        this.#fit();
      } else {
        // Its middle comes nearer to that of the whole on the way.
        const part = clamp((distance - before.distance) / Math.max(1e-6, whole.distance - before.distance), 0, 1);
        this.#isMoved = true;
        this.#goal = this.#limited({ ...before, x: before.x + (whole.x - before.x) * part, z: before.z + (whole.z - before.z) * part, distance });
      }
    } else {
      this.#isMoved = true;
      // A button goes to the room that is arranged, which may be small and at the edge; fingers go where they are.
      const room = isDrag ? undefined : this.#level().rooms.find(({ id }) => id === this.#pickedId);
      const part = room && factor < 1 ? 1 - factor * factor : 0;
      const [x, z] = room ? [before.x + (room.x - before.x) * part, before.z + (room.z - before.z) * part] : [before.x, before.z];
      this.#goal = this.#limited({ ...before, x, z, distance: before.distance * factor });
    }
    this.#follow(isDrag);
    return Math.abs(this.#goal.distance - before.distance) > 1e-3;
  }

  /** Moves the house under two fingers, in pixels. */
  pan(dx: number, dy: number): void {
    const { y, yaw, pitch, distance } = this.#goal;
    const metre = viewOf(this.#goal, this.#stage).toStage([this.#goal.x, y, this.#goal.z]).scale;
    const [right, forth] = [-dx / metre, -dy / metre / Math.sin(pitch)];
    this.#goal = this.#limited({
      y, yaw, pitch, distance,
      x: this.#goal.x + Math.cos(yaw) * right + Math.sin(yaw) * forth,
      z: this.#goal.z - Math.sin(yaw) * right + Math.cos(yaw) * forth,
    });
    // Two fingers that only zoom are never quite in step: that alone is not yet moving the house.
    const from = this.#fitted;
    if (!from || Math.hypot(this.#goal.x - from.x, this.#goal.z - from.z) * metre > PAN_PX) this.#isMoved = true;
    this.#follow(true);
  }

  /** Asks for a new picture; many wishes before the next frame are one. */
  draw(): void {
    if (this.#frame || this.#isGone || this.#isLost || document.hidden) return;
    window.clearTimeout(this.#timer);
    this.#timer = 0;
    this.#frame = requestAnimationFrame(this.#onFrame);
  }

  #follow(isDrag: boolean): void {
    if (isDrag || this.#still) this.#eye = this.#goal;
    this.draw();
  }

  #limited(eye: Eye): Eye {
    const { ground } = this.#level();
    // The eye that sees the whole may look a little beside the plate.
    const beside = (axis: 'x' | 'z', size: number) => 2 * Math.max(this.#before === null ? 0 : ARRANGE_AIR, this.#whole ? Math.abs(this.#whole[axis] - ground[axis]) - size / 2 : 0);
    return withinLimits(eye, { ...ground, width: ground.width + beside('x', ground.width), depth: ground.depth + beside('z', ground.depth) }, this.#farthest, this.#model.levels.at(-1)!.base);
  }

  /** The current level: the one asked for, or the lowest while there is none like it. */
  #level(): HouseLevel {
    const { levels } = this.#model;
    return levels.find(({ id }) => id === this.#levelId) ?? levels[0] ?? NOWHERE;
  }

  #isDrawn(level: HouseLevel): boolean {
    const { levels } = this.#model;
    return Math.abs(levels.indexOf(level) - levels.indexOf(this.#level())) <= NEIGHBOURS;
  }

  /** How much one sees of the walls of a level above. */
  #ghostOf(level: HouseLevel): number {
    if (!this.#isDrawn(level)) return 0;
    const { y, pitch, distance } = this.#eye;
    const over = y + Math.sin(pitch) * distance - level.base;
    return GHOST * this.#ghosts * (1 - ramp(pitch, GHOST_PITCH)) * ramp(over, GHOST_NEAR);
  }

  #rest(): void {
    cancelAnimationFrame(this.#frame);
    window.clearTimeout(this.#timer);
    this.#frame = 0;
    this.#timer = 0;
  }

  readonly #onLost = (event: Event): void => {
    // The browser may give the graphics back (a phone that slept); if it does not, the list stays.
    event.preventDefault();
    this.#isLost = true;
    this.#rest();
  };

  readonly #onRestored = (): void => {
    if (this.#isGone) return;
    this.#isLost = false;
    this.#walls.clear();
    this.#pictures.clear();
    this.#shown.clear();
    this.#plates.clear();
    try {
      this.#build();
      this.#buildModel();
      this.#takePictures();
    } catch {
      this.#options.onLost();
      return;
    }
    this.draw();
  };

  readonly #onVisible = (): void => {
    if (document.hidden) {
      this.#rest();
      return;
    }
    this.#last = 0;
    this.draw();
  };

  /** The plates that shall be in sight: that of the level, and the lowest one drawn below it unless rooms are arranged. */
  #standing(): readonly GroundAt[] {
    const level = this.#level();
    const lowest = this.#before === null ? this.#model.levels.find((each) => this.#isDrawn(each)) : undefined;
    return lowest && lowest !== level ? [level.ground, { ...lowest.ground, y: lowest.base }] : [level.ground];
  }

  /** The eye that fits what is chosen, unless someone looks elsewhere. */
  #fit(keeps = this.#isMoved): void {
    const { levels } = this.#model;
    const level = this.#level();
    const { base, ground, rooms, speakers } = level;
    // An empty house that is arranged still needs an eye: something is drawn on it.
    if (this.#stage.width < 2 || (this.#isEmpty() && this.#before === null)) return;
    let { yaw, pitch } = this.#hasStood ? this.#goal : firstLook(this.#stage);
    // Arranging that began before the first picture: it is steep from the start, and the first look is the one to go back to.
    if (!this.#hasStood && this.#before !== null) {
      this.#before = { ...this.#before, eye: { ...this.#before.eye, yaw, pitch } };
      [yaw, pitch] = [arrangingYaw(this.#before.yaw, yaw), PITCH_MAX];
    }
    const look = { yaw, pitch };
    const { width, height, covered, above } = this.#stage;
    const free = height - covered - above;
    // A phone on its side has little height, and the house needs most of it.
    const [margin, strip] = width < 600 || free < 320 ? [18, Math.min(36, free * 0.1)] : [48, 64];
    // A phone that arranges needs all of it for the one level.
    const isAlone = this.#before !== null && width < 600;
    const spare = { above: isAlone || level === levels.at(-1) ? 0 : strip, below: isAlone || this.#before === null || level === levels[0] ? 0 : strip };
    const own = standingOn(level);
    const roomy = [...this.#standing(), ...(this.#isRoomToDraw ? [roomInFront(own.length > 0 ? own : [ground])] : [])];
    const close = eyeFor(roomy, look, this.#stage, margin / 2, base, spare);
    const whole = this.#before === null ? close : { ...close, distance: close.distance * ARRANGE_WIDER };
    const stack = levels.length > 1 ? stackDistance(levels.filter((each) => this.#isDrawn(each)), whole, this.#stage, margin) : 0;
    this.#whole = whole;
    this.#farthest = Math.max(whole.distance * 1.12, stack);
    if (keeps) {
      this.#goal = this.#limited(this.#goal);
      return;
    }
    this.#goal = { ...this.#goal, ...look };
    const chosen = this.#isOverview ? null : this.#chosen;
    const speaker = chosen?.kind === 'speaker' ? speakers.find(({ id }) => id === chosen.id) : undefined;
    const room = rooms.find(({ id }) => id === (chosen?.kind === 'room' ? chosen.id : speaker?.roomId));
    if (speaker) {
      const near = room ? eyeFor([room], look, this.#stage, margin * 1.3, base).distance * 0.85 : 11;
      this.#goal = { x: speaker.x, y: base, z: speaker.z, ...look, distance: Math.max(DISTANCE_MIN, near) };
    } else {
      this.#goal = room ? eyeFor([room], look, this.#stage, margin * 1.3, base) : { ...whole, distance: Math.min(this.#farthest, whole.distance * this.#away) };
    }
    this.#fitted = this.#goal;
    if (!this.#hasStood || this.#still) this.#eye = { ...this.#goal };
    this.#hasStood = true;
  }

  readonly #onFrame = (now: number): void => {
    this.#frame = 0;
    const seconds = this.#last === 0 ? 0.016 : Math.min(0.1, (now - this.#last) / 1000);
    this.#last = now;
    const isMoving = this.#step(seconds);
    // Only what is in colour moves: gray levels ask for no pictures.
    const { rooms, speakers } = this.#level();
    const isSlow = !this.#still && [...rooms, ...speakers].some(({ id }) => this.#looks.get(id)?.moves);
    if (isSlow) this.#time += seconds;
    this.#paint();
    if (isMoving) this.draw();
    else if (isSlow) this.#timer = window.setTimeout(() => this.draw(), SLOW_FRAME_MS);
    else this.#last = 0;
  };

  /** One step of everything on its way; false once all is there. */
  #step(seconds: number): boolean {
    let isMoving = false;
    const towards = (value: number, goal: number, speed: number, near: number): number => {
      const next = goal + (value - goal) * Math.exp(-seconds * speed);
      if (this.#still || Math.abs(next - goal) < near) return goal;
      isMoving = true;
      return next;
    };
    const { x, y, z, yaw, pitch, distance } = this.#goal;
    this.#eye = {
      x: towards(this.#eye.x, x, 7, 0.002),
      y: towards(this.#eye.y, y, 7, 0.002),
      z: towards(this.#eye.z, z, 7, 0.002),
      yaw: towards(this.#eye.yaw, yaw, 7, 0.0004),
      pitch: towards(this.#eye.pitch, pitch, 7, 0.0004),
      distance: towards(this.#eye.distance, distance, 7, 0.005),
    };
    // The covers lie so that they are read from where one stands.
    const quarter = Math.round(this.#goal.yaw / (Math.PI / 2)) * (Math.PI / 2);
    this.#rug = towards(this.#rug, nearestTurn(quarter, this.#rug), 6, 0.001);
    const current = this.#level();
    const chosen = this.#active();
    const inside = this.#openRoom();
    this.#ghosts = towards(this.#ghosts, chosen === null && this.#before === null ? 1 : 0, 7, 0.004);
    this.#settle(current, towards);
    for (const level of this.#model.levels) {
      const goal: ShownLevel = { solid: level.base <= current.base && this.#isDrawn(level) ? 1 : 0, gray: level === current ? 0 : 1 };
      const shown = this.#levels.get(level.id) ?? goal;
      this.#levels.set(level.id, { solid: towards(shown.solid, goal.solid, 7, 0.004), gray: towards(shown.gray, goal.gray, 7, 0.004) });
    }
    for (const { id, isCurrent } of this.#model.levels.flatMap((level) => level.rooms.map((room) => ({ id: room.id, isCurrent: level === current })))) {
      const shown = this.#shownOf(id);
      const look = this.#looks.get(id);
      const picture = look?.picture ? (this.#pictures.get(look.picture.key) ?? null) : null;
      // The next cover fades in from a low light; a room that falls quiet keeps its cover until it is dark.
      if (picture && shown.picture !== picture) {
        shown.play = Math.min(shown.play, 0.25);
        shown.picture = picture;
      }
      const play = picture ? (look?.play ?? 0) : 0;
      shown.play = isCurrent ? towards(shown.play, play, 3.2, 0.004) : play;
      if (shown.play === 0) shown.picture = picture;
      shown.away = towards(shown.away, chosen !== null && inside !== id ? 0.5 : 0, 6, 0.004);
    }
    return isMoving;
  }

  /** A room that is let go goes to its place and down to the floor. */
  #settle({ rooms }: HouseLevel, towards: (value: number, goal: number, speed: number, near: number) => number): void {
    const [held, lifted] = [this.#held, this.#lifted];
    if (!lifted) return;
    const home = held ?? rooms.find(({ id }) => id === lifted.id);
    const next = home && { id: lifted.id, x: towards(lifted.x, home.x, 14, 0.004), z: towards(lifted.z, home.z, 14, 0.004), lift: towards(lifted.lift, held ? HELD_LIFT : 0, 14, 0.004) };
    this.#lifted = next && (held || next.lift > 0 || next.x !== home.x || next.z !== home.z) ? next : null;
  }

  /** The current level in two parts: what stands on it, and the room that is lifted off it. */
  #parts(): { readonly standing: HouseLevel; readonly lifted: HouseLevel | null } {
    const held = this.#heldSpeaker;
    const current = this.#level();
    // A speaker in hand turns to its room as it will stand there.
    const level = held ? { ...current, speakers: current.speakers.map((speaker) => (speaker.id === held.id ? { ...speaker, x: held.x, z: held.z } : speaker)) } : current;
    const room = this.#lifted && level.rooms.find(({ id }) => id === this.#lifted!.id);
    if (!room) return { standing: level, lifted: null };
    const { id, x, z, lift } = this.#lifted!;
    const isIts = ({ roomId }: HouseSpeaker) => roomId === id;
    return {
      standing: { ...level, rooms: level.rooms.filter((each) => each !== room), speakers: level.speakers.filter((each) => !isIts(each)) },
      lifted: {
        ...level,
        base: level.base + lift,
        rooms: [{ ...room, x, z }],
        speakers: level.speakers.filter(isIts).map((speaker) => ({ ...speaker, x: speaker.x + x - room.x, z: speaker.z + z - room.z })),
      },
    };
  }

  /** What is chosen, while its level is the current one. */
  #active(): Chosen {
    return levelWith({ levels: [this.#level()] }, this.#chosen) ? this.#chosen : null;
  }

  /** The room that is open, by itself or by one of its speakers. */
  #openRoom(): string | null {
    const chosen = this.#active();
    if (chosen?.kind !== 'speaker') return chosen?.id ?? null;
    return this.#level().speakers.find(({ id }) => id === chosen.id)?.roomId ?? null;
  }

  #isEmpty(): boolean {
    return this.#model.levels.every(({ id, rooms, speakers }) => id === null && rooms.length + speakers.length === 0);
  }

  #shownOf(id: string): ShownHouse {
    let shown = this.#shown.get(id);
    if (!shown) {
      shown = { play: 0, away: 0, picture: null };
      this.#shown.set(id, shown);
    }
    return shown;
  }

  /* ---------- What the graphics card holds ---------- */

  #build(): void {
    const gl = this.#gl;
    this.#solid = this.#program(SOLID_VERTEX, SOLID_FRAGMENT);
    this.#floor = this.#program(FLAT_VERTEX, FLOOR_FRAGMENT);
    this.#shade = this.#program(FLAT_VERTEX, SHADE_FRAGMENT);
    this.#speaker = this.#mesh(speakerMesh());
    this.#flat = this.#mesh(new Float32Array([-1, -1, 1, -1, 1, 1, -1, -1, 1, 1, -1, 1]), true);
    this.#blank = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.#blank);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([128, 128, 128, 255]));
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
  }

  #buildModel(): void {
    if (this.#isLost) return;
    const { levels } = this.#model;
    for (const mesh of [...this.#walls.values(), ...this.#plates.values()]) this.#drop(mesh);
    this.#walls = new Map(levels.flatMap(({ rooms }) => rooms).map(({ id, width, depth }) => [id, this.#mesh(wallMesh(width, depth))]));
    this.#plates = new Map(levels.map(({ id, ground }) => [id, this.#mesh(plateMesh(ground.width, ground.depth))]));
    for (const id of this.#levels.keys()) if (!this.#plates.has(id)) this.#levels.delete(id);
    for (const id of this.#shown.keys()) if (!this.#walls.has(id)) this.#shown.delete(id);
  }

  #program(vertex: string, fragment: string): Program {
    const gl = this.#gl;
    const program = gl.createProgram();
    for (const [kind, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
      const shader = gl.createShader(kind);
      if (!shader) throw new Error('No shader.');
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      gl.attachShader(program, shader);
      gl.deleteShader(shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      const reason = gl.getProgramInfoLog(program) || gl.getAttachedShaders(program)?.map((shader) => gl.getShaderInfoLog(shader)).join('\n');
      throw new Error(`The house cannot be drawn: ${reason ?? ''}`);
    }
    const places = new Map<string, WebGLUniformLocation | null>();
    return {
      program,
      at: (name) => {
        let place = places.get(name);
        if (place === undefined) {
          place = gl.getUniformLocation(program, name);
          places.set(name, place);
        }
        return place;
      },
    };
  }

  #mesh(corners: Float32Array, isFlat = false): Mesh {
    const gl = this.#gl;
    const array = gl.createVertexArray();
    const buffer = gl.createBuffer();
    gl.bindVertexArray(array);
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, corners, gl.STATIC_DRAW);
    const parts = isFlat ? [2] : [3, 3, 2];
    const stride = isFlat ? 2 : CORNER_FLOATS;
    let offset = 0;
    parts.forEach((size, index) => {
      gl.enableVertexAttribArray(index);
      gl.vertexAttribPointer(index, size, gl.FLOAT, false, stride * 4, offset * 4);
      offset += size;
    });
    gl.bindVertexArray(null);
    return { array, buffer, count: corners.length / stride };
  }

  #drop(mesh: Mesh | null | undefined): void {
    if (!mesh) return;
    this.#gl.deleteVertexArray(mesh.array);
    this.#gl.deleteBuffer(mesh.buffer);
  }

  /** Takes each picture once and lets go of those no room shows any more. Rooms of one playback share theirs. */
  #takePictures(): void {
    const gl = this.#gl;
    const wanted = new Map([...this.#looks.values()].flatMap(({ picture }) => (picture ? [[picture.key, picture] as const] : [])));
    for (const [key, { source, corner }] of wanted) {
      if (this.#pictures.has(key)) continue;
      const texture = gl.createTexture();
      gl.bindTexture(gl.TEXTURE_2D, texture);
      // A power of two and never larger than needed, so the smaller copies are even and quick to make.
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = PICTURE_PX;
      canvas.getContext('2d')?.drawImage(source as CanvasImageSource, 0, 0, canvas.width, canvas.height);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, canvas);
      gl.generateMipmap(gl.TEXTURE_2D);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      const sharper = gl.getExtension('EXT_texture_filter_anisotropic');
      if (sharper) gl.texParameterf(gl.TEXTURE_2D, sharper.TEXTURE_MAX_ANISOTROPY_EXT, 4);
      this.#pictures.set(key, { texture, key, corner });
    }
    const shown = new Set([...this.#shown.values()].map(({ picture }) => picture?.key));
    for (const [key, { texture }] of this.#pictures) {
      if (wanted.has(key) || shown.has(key)) continue;
      gl.deleteTexture(texture);
      this.#pictures.delete(key);
    }
  }

  /* ---------- A picture ---------- */

  #paint(): void {
    const gl = this.#gl;
    const view = viewOf(this.#eye, this.#stage);
    gl.viewport(0, 0, this.#canvas.width, this.#canvas.height);
    // The depth is only cleared while it may be written, and a see-through level left that off.
    this.#blend(false);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    if (this.#isEmpty() && this.#before === null) return;
    const current = this.#level();
    const { standing, lifted } = this.#parts();
    // From the lowest up, so that what one sees through is there already.
    for (const each of this.#model.levels) {
      const level = each === current ? standing : each;
      const { solid, gray } = this.#levels.get(level.id)!;
      const dress: Dress = { gray, solid, walls: Math.max(solid, this.#ghostOf(level)) };
      if (dress.walls === 0) continue;
      if (solid < 1) {
        // Its nearest surfaces first, so that a wall behind another one does not show through it.
        gl.colorMask(false, false, false, false);
        this.#blend(false);
        this.#paintBodies(view, level, dress);
        gl.colorMask(true, true, true, true);
      }
      this.#paintLevel(view, level, dress);
      if (each !== current || (lifted === null && this.#pickedId === null && this.#marks === null)) continue;
      this.#paintMarks(view, current);
      if (lifted) this.#paintThings(view, lifted, { gray: 0, solid: 1, walls: 1 });
    }
    gl.bindVertexArray(null);
    this.#options.onDraw(view, lifted ? { ...current, rooms: [...standing.rooms, ...lifted.rooms], speakers: [...standing.speakers, ...lifted.speakers] } : standing);
  }

  /** The colour things of a place go towards, and how far: gray, or behind the room that is open. */
  #awayOf(id: string | null, gray: number): readonly [number, number, number, number] {
    const chosen = this.#active();
    const behind = id === null ? (chosen && chosen.kind !== 'speaker' ? 0.5 : 0) : this.#shownOf(id).away;
    const play = id === null ? 0 : this.#shownOf(id).play;
    return [...this.#scheme.plate, Math.max(behind, gray * (GRAY + (GRAY_PLAYING - GRAY) * play))];
  }

  #contrast(): number {
    return 0.12 + this.#scheme.shade * 0.34;
  }

  /** Where the held room lands or the outline of the chosen or drawn one, with the lines it keeps to. They lie over everything. */
  #paintMarks(view: View, { base, rooms }: HouseLevel): void {
    const gl = this.#gl;
    const held = this.#held;
    const room = rooms.find(({ id }) => id === (this.#lifted?.id ?? this.#pickedId));
    const settling = this.#lifted !== null && !held;
    const drawn = this.#marks?.box;
    const half = (size: number) => size / 2 + WALL.thickness;
    // The chosen room is outlined on its walls, where its handles are; what is still to be put down, on the floor.
    const high = held || drawn ? base : base + WALL.height;
    const lineAt = ({ x, z }: Spot, y = base) => LINE_PX / view.toStage([x, y, z]).scale;
    this.#blend(true);
    this.#useShade(view);
    gl.disable(gl.DEPTH_TEST);
    const at = held ? held.spot : room;
    const outlined = drawn ?? (room && at && !settling ? { x: at.x, z: at.z, width: room.width, depth: room.depth } : null);
    if (outlined) {
      const { x, z, width, depth } = outlined;
      if (held || drawn) this.#shadow(x, base, z, half(width), half(depth), WALL.radius, 0.02, 0.2, this.#scheme.ring);
      gl.uniform1f(this.#shade.at('uLine'), lineAt(outlined, high));
      this.#shadow(x, high, z, half(width), half(depth), WALL.radius, 0.1, 1, this.#scheme.ring);
      gl.uniform1f(this.#shade.at('uLine'), 0);
    }
    for (const { axis, at: where, from, to } of held?.guides ?? this.#marks?.guides ?? []) {
      // A little over the ends, so that it is seen where the outline runs along it.
      const [middle, long] = [(from + to) / 2, (to - from) / 2 + 0.6];
      const line = lineAt(axis === 'x' ? { x: where, z: middle } : { x: middle, z: where });
      if (axis === 'x') this.#shadow(where, base, middle, line * 0.6, long, 0, line * 0.6, 1, this.#scheme.ring);
      else this.#shadow(middle, base, where, long, line * 0.6, 0, line * 0.6, 1, this.#scheme.ring);
    }
    gl.enable(gl.DEPTH_TEST);
  }

  /** Everything of a level, with its shadows. */
  #paintLevel(view: View, level: HouseLevel, dress: Dress): void {
    const { shade } = this.#scheme;
    const { base, ground } = level;
    const { solid } = dress;
    if (solid > 0) {
      // The shade of the plate on the page or the level below.
      this.#blend(true);
      this.#useShade(view);
      this.#shadow(ground.x - SUN[0] * 0.7, base - PLATE.thickness, ground.z - SUN[2] * 0.7, ground.width / 2, ground.depth / 2, 0.8, 0.75, shade * 0.8 * solid);
      this.#blend(solid < 1);
      this.#paintPlate(view, level, dress);
    }
    this.#paintThings(view, level, dress);
  }

  /** The rooms and speakers of a level, with their shadows. */
  #paintThings(view: View, level: HouseLevel, dress: Dress): void {
    const { ring, shade } = this.#scheme;
    const { base, rooms, speakers } = level;
    const gl = this.#gl;
    const { gray, solid } = dress;
    const isWhole = solid === 1;
    if (solid > 0) {
      this.#blend(true);
      this.#useShade(view);
      const half = (size: number) => size / 2 + WALL.thickness;
      for (const { x, z, width, depth } of rooms) {
        this.#shadow(x - SUN[0] * 0.42, base + 0.004, z - SUN[2] * 0.42, half(width) - 0.04, half(depth) - 0.04, WALL.radius, 0.3, shade * 0.75 * solid);
      }
      this.#blend(!isWhole);
      this.#paintFloors(view, level, dress);
    }
    this.#blend(!isWhole);
    this.#paintWalls(view, level, dress);
    if (solid === 0) return;

    this.#blend(true);
    this.#useShade(view);
    const chosen = this.#active();
    for (const { id, roomId, x, z } of speakers) {
      const faded = 1 - this.#awayOf(roomId, gray)[3];
      this.#shadow(x - SUN[0] * 0.2, base + 0.013, z - SUN[2] * 0.2, 0.2, 0.18, 0.12, 0.2, shade * 1.5 * faded * solid);
      if (chosen?.kind === 'speaker' && chosen.id === id) {
        gl.uniform1f(this.#shade.at('uRing'), 0.44);
        gl.uniform4f(this.#shade.at('uAt'), x, base + 0.015, z, 0);
        gl.uniform2f(this.#shade.at('uReach'), 0.6, 0.6);
        gl.uniform4f(this.#shade.at('uColour'), ...ring, 1);
        gl.drawArrays(gl.TRIANGLES, 0, this.#flat.count);
        gl.uniform1f(this.#shade.at('uRing'), 0);
      }
    }
    this.#blend(!isWhole);
    this.#paintSpeakers(view, level, dress);
  }

  /** The surfaces of a level without its shadows. */
  #paintBodies(view: View, level: HouseLevel, dress: Dress): void {
    if (dress.solid > 0) {
      this.#paintPlate(view, level, dress);
      this.#paintFloors(view, level, dress);
      this.#paintSpeakers(view, level, dress);
    }
    this.#paintWalls(view, level, dress);
  }

  #paintPlate(view: View, { id, ground, base }: HouseLevel, { solid }: Dress): void {
    const { plate, plateSide } = this.#scheme;
    this.#useSolid(view, solid);
    this.#body(this.#plates.get(id)!, [ground.x, base, ground.z, 0], [plateSide, plate, plate], PLATE.thickness, [0, 0, 0, 0]);
  }

  #paintFloors(view: View, { rooms, base }: HouseLevel, { gray, solid }: Dress): void {
    const gl = this.#gl;
    const { plate, shade } = this.#scheme;
    const flat = this.#floor;
    gl.useProgram(flat.program);
    gl.uniformMatrix4fv(flat.at('uView'), false, view.matrix);
    gl.uniform1f(flat.at('uTime'), this.#time);
    gl.uniform1f(flat.at('uLively'), 1 - gray);
    gl.uniform1f(flat.at('uAlpha'), solid);
    gl.uniform1f(flat.at('uContrast'), this.#contrast());
    gl.uniform1f(flat.at('uLines'), 0.045 + shade * 0.05);
    gl.uniform2f(flat.at('uSunFall'), SUN_FALL[0] * 0.55, SUN_FALL[1] * 0.55);
    gl.uniform1f(flat.at('uCorner'), WALL.radius - WALL.thickness);
    gl.bindVertexArray(this.#flat.array);
    for (const { id, x, z, width, depth } of rooms) {
      const look = this.#looks.get(id);
      const shown = this.#shownOf(id);
      const rug = Math.min(width, depth) * 0.31;
      gl.uniform4f(flat.at('uAt'), x, base + 0.008, z, 0);
      gl.uniform2f(flat.at('uReach'), width / 2 + 0.02, depth / 2 + 0.02);
      gl.uniform2f(flat.at('uHalf'), width / 2, depth / 2);
      gl.uniform3fv(flat.at('uFloor'), look?.floor ?? plate);
      gl.uniform3fv(flat.at('uLit'), look?.lit ?? plate);
      gl.uniform1f(flat.at('uPlay'), shown.picture ? shown.play : 0);
      gl.uniform1f(flat.at('uRug'), shown.picture ? Math.min(1, shown.play * 1.5) * (1 - gray) : 0);
      gl.uniform4f(flat.at('uRugAt'), rug, 0, Math.cos(this.#rug), -Math.sin(this.#rug));
      gl.uniform1f(flat.at('uRugCorner'), rug * 2 * (shown.picture?.corner ?? 0));
      gl.uniform4fv(flat.at('uAway'), this.#awayOf(id, gray));
      gl.bindTexture(gl.TEXTURE_2D, shown.picture?.texture ?? this.#blank);
      gl.drawArrays(gl.TRIANGLES, 0, this.#flat.count);
    }
  }

  #paintWalls(view: View, { rooms, base }: HouseLevel, { gray, solid, walls }: Dress): void {
    const gl = this.#gl;
    const { wall, wallTop } = this.#scheme;
    this.#useSolid(view, walls);
    for (const { id, x, z, width, depth } of rooms) {
      const mesh = this.#walls.get(id);
      const shown = this.#shownOf(id);
      if (!mesh) continue;
      gl.bindTexture(gl.TEXTURE_2D, shown.picture?.texture ?? this.#blank);
      gl.uniform1f(this.#solid.at('uGlow'), shown.picture ? shown.play * 0.62 : 0);
      gl.uniform2f(this.#solid.at('uHalf'), width / 2, depth / 2);
      // See-through, the colour of a wall is lost on the page. The one of a speaker stands out in light and in dark.
      const ghost = grayOf(this.#looks.get(id)?.body ?? wall);
      const [side, top] = [mixed(ghost, wall, solid), mixed(ghost, wallTop, solid)];
      const [r, g, b, away] = this.#awayOf(id, gray);
      this.#body(mesh, [x, base, z, 0], [side, top, top], WALL.height, [r, g, b, away * solid]);
    }
  }

  #paintSpeakers(view: View, { speakers, base }: HouseLevel, { gray, solid }: Dress): void {
    this.#useSolid(view, solid);
    for (const { id, roomId, x, z, turn } of speakers) {
      const look = this.#looks.get(roomId ?? id);
      if (!look) continue;
      const cone = this.#sounding.has(id) ? look.litCone : look.cone;
      const body = mixed(look.body, look.litBody, roomId === null ? look.play : this.#shownOf(roomId).play);
      this.#body(this.#speaker, [x, base, z, turn], [body, cone, look.rim], SPEAKER.height, this.#awayOf(roomId, gray));
    }
  }

  #blend(on: boolean): void {
    const gl = this.#gl;
    if (on) gl.enable(gl.BLEND);
    else gl.disable(gl.BLEND);
    gl.depthMask(!on);
  }

  #useSolid(view: View, alpha: number): void {
    const gl = this.#gl;
    const { program, at } = this.#solid;
    gl.useProgram(program);
    gl.uniformMatrix4fv(at('uView'), false, view.matrix);
    gl.uniform3f(at('uSun'), ...SUN);
    gl.uniform1f(at('uContrast'), this.#contrast());
    gl.uniform1f(at('uAlpha'), alpha);
    gl.uniform1f(at('uGlow'), 0);
  }

  #body(mesh: Mesh, at: readonly [number, number, number, number], colours: readonly Colour[], tall: number, away: readonly number[]): void {
    const gl = this.#gl;
    const { at: place } = this.#solid;
    gl.bindVertexArray(mesh.array);
    gl.uniform4f(place('uAt'), ...at);
    gl.uniform3fv(place('uColours'), colours.flat());
    gl.uniform1f(place('uTall'), tall);
    gl.uniform4fv(place('uAway'), away);
    gl.drawArrays(gl.TRIANGLES, 0, mesh.count);
  }

  #useShade(view: View): void {
    const gl = this.#gl;
    gl.useProgram(this.#shade.program);
    gl.uniformMatrix4fv(this.#shade.at('uView'), false, view.matrix);
    gl.uniform1f(this.#shade.at('uRing'), 0);
    gl.uniform1f(this.#shade.at('uLine'), 0);
    gl.bindVertexArray(this.#flat.array);
  }

  #shadow(x: number, y: number, z: number, halfX: number, halfZ: number, corner: number, soft: number, strength: number, colour: Colour = [0, 0, 0]): void {
    const gl = this.#gl;
    const { at } = this.#shade;
    gl.uniform4f(at('uAt'), x, y, z, 0);
    gl.uniform2f(at('uReach'), halfX + soft, halfZ + soft);
    gl.uniform2f(at('uHalf'), halfX, halfZ);
    gl.uniform1f(at('uCorner'), corner);
    gl.uniform1f(at('uSoft'), soft);
    gl.uniform4f(at('uColour'), ...colour, Math.min(1, strength));
    gl.drawArrays(gl.TRIANGLES, 0, this.#flat.count);
  }
}
