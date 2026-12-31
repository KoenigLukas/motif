/**
 * The few shapes of the house as triangles (pure functions): a profile swept around a rectangle with round
 * corners makes the walls, the plate and the body of a speaker. Every corner has eight numbers: its place, its
 * normal, its material and how much of the light of the cover it takes.
 */
export const CORNER_FLOATS = 8;

/** One edge of a profile: from one point to the next, `inset` metres from the outline and `y` high. */
interface Edge {
  readonly from: readonly [inset: number, y: number];
  readonly to: readonly [inset: number, y: number];
  /** The normal: outwards and upwards. */
  readonly normal: readonly [number, number];
  readonly material: number;
  readonly glow?: number;
}

const STEPS = 7;
const DIAGONAL = Math.SQRT1_2;

/** The outline as arcs around the four corners: each point has the centre of its arc and its direction. */
function outline(width: number, depth: number, radius: number): readonly (readonly [number, number, number, number])[] {
  const [x, z] = [width / 2 - radius, depth / 2 - radius];
  const centres = [[x, z], [-x, z], [-x, -z], [x, -z]] as const;
  return centres.flatMap(([cx, cz], corner) =>
    Array.from({ length: STEPS + 1 }, (_, step) => {
      const angle = ((corner + step / STEPS) * Math.PI) / 2;
      return [cx, cz, Math.cos(angle), Math.sin(angle)] as const;
    }),
  );
}

function sweep(out: number[], width: number, depth: number, radius: number, edges: readonly Edge[]): void {
  const points = outline(width, depth, radius);
  points.forEach((point, index) => {
    const next = points[(index + 1) % points.length]!;
    for (const { from, to, normal, material, glow = 0 } of edges) {
      const corner = ([cx, cz, nx, nz]: readonly [number, number, number, number], [inset, y]: readonly [number, number]) => [
        cx + nx * (radius - inset), y, cz + nz * (radius - inset),
        nx * normal[0], normal[1], nz * normal[0],
        material, glow,
      ];
      const [a, b, c, d] = [corner(point, from), corner(next, from), corner(next, to), corner(point, to)];
      out.push(...a, ...b, ...c, ...a, ...c, ...d);
    }
  });
}

/** A flat lid inside the outline. */
function lid(out: number[], width: number, depth: number, radius: number, inset: number, y: number, material: number): void {
  const points = outline(width, depth, radius).map(([cx, cz, nx, nz]) => [cx + nx * (radius - inset), y, cz + nz * (radius - inset), 0, 1, 0, material, 0]);
  points.forEach((point, index) => {
    out.push(0, y, 0, 0, 1, 0, material, 0, ...point, ...points[(index + 1) % points.length]!);
  });
}

export const WALL = { height: 0.62, thickness: 0.13, radius: 0.26 } as const;

/** Low walls around an inner floor of `width` by `depth`, their edges softened. Material 0 is the side, 1 the top. */
export function wallMesh(width: number, depth: number): Float32Array {
  const { height, thickness, radius } = WALL;
  const soft = 0.028;
  const out: number[] = [];
  sweep(out, width + 2 * thickness, depth + 2 * thickness, radius, [
    { from: [0, 0], to: [0, height - soft], normal: [1, 0], material: 0 },
    { from: [0, height - soft], to: [soft, height], normal: [DIAGONAL, DIAGONAL], material: 1 },
    { from: [soft, height], to: [thickness - soft, height], normal: [0, 1], material: 1 },
    { from: [thickness - soft, height], to: [thickness, height - soft], normal: [-DIAGONAL, DIAGONAL], material: 1, glow: 0.6 },
    { from: [thickness, height - soft], to: [thickness, 0], normal: [-1, 0], material: 0, glow: 1 },
  ]);
  return new Float32Array(out);
}

export const PLATE = { thickness: 0.24 } as const;

/** The plate a level stands on; its upper side is at `y` 0. */
export function plateMesh(width: number, depth: number): Float32Array {
  const [radius, soft, thick] = [0.7, 0.05, PLATE.thickness];
  const out: number[] = [];
  sweep(out, width, depth, radius, [
    { from: [0, -thick], to: [0, -soft], normal: [1, 0], material: 0 },
    { from: [0, -soft], to: [soft, 0], normal: [DIAGONAL, DIAGONAL], material: 1 },
  ]);
  lid(out, width, depth, radius, soft, 0, 1);
  return new Float32Array(out);
}

export const SPEAKER = { width: 0.4, depth: 0.34, height: 0.78 } as const;

/** Rings from the outside to the middle of a cone on the front of a speaker: radius, how far it stands out, how far it leans. */
function cone(out: number[], y: number, radius: number): void {
  const front = SPEAKER.depth / 2;
  const rings = [
    { r: 1.12, z: 0.004, lean: 0, material: 2 },
    { r: 1, z: 0.016, lean: 0.25, material: 2 },
    { r: 0.96, z: 0.012, lean: -0.55, material: 1 },
    { r: 0.36, z: 0.004, lean: -0.55, material: 1 },
    { r: 0.34, z: 0.008, lean: 0.7, material: 2 },
    { r: 0, z: 0.022, lean: 0, material: 2 },
  ];
  const sides = 24;
  for (let ring = 0; ring + 1 < rings.length; ring += 1) {
    const [outer, inner] = [rings[ring]!, rings[ring + 1]!];
    for (let side = 0; side < sides; side += 1) {
      const corner = ({ r, z, lean }: (typeof rings)[number], index: number) => {
        const angle = (index / sides) * 2 * Math.PI;
        const [cos, sin] = [Math.cos(angle), Math.sin(angle)];
        const flat = Math.sqrt(1 - lean * lean);
        return [cos * r * radius, y + sin * r * radius, front + z, cos * lean, sin * lean, flat, inner.material, 0];
      };
      const [a, b, c, d] = [corner(outer, side), corner(outer, side + 1), corner(inner, side + 1), corner(inner, side)];
      out.push(...a, ...b, ...c, ...a, ...c, ...d);
    }
  }
}

/** The drawn speaker of the app (SpeakerCabinet) as a body: a small cone above a large one, looking to the front. */
export function speakerMesh(): Float32Array {
  const { width, depth, height } = SPEAKER;
  const [radius, soft] = [0.05, 0.025];
  const out: number[] = [];
  sweep(out, width, depth, radius, [
    { from: [0, 0], to: [0, height - soft], normal: [1, 0], material: 0 },
    { from: [0, height - soft], to: [soft, height], normal: [DIAGONAL, DIAGONAL], material: 0 },
  ]);
  lid(out, width, depth, radius, soft, height, 0);
  cone(out, height * 0.33, 0.145);
  cone(out, height * 0.77, 0.082);
  return new Float32Array(out);
}
