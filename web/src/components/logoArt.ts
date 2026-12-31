/** The drawing of the logo (ADR 0192), in a box of 64 x 64: two houses in one projection, turned 26 degrees and seen from 24 degrees above. */

/** What lies behind the front, from back to front: the sides and the round roofs in steps from their shade to their light. */
export const LOGO_DEPTH: readonly (readonly [path: string, colour: string])[] = [
  ['M50.04 15.71L49.54 15.37L39.92 7.35L40.41 7.68ZM49.54 15.37L48.98 15.14L39.35 7.12L39.92 7.35Z', 'var(--motif-logo-roof-low)'],
  ['M48.98 15.14L48.36 15.03L38.74 7L39.35 7.12Z', 'color-mix(in srgb, var(--motif-logo-roof) 16%, var(--motif-logo-roof-low))'],
  ['M48.36 15.03L47.72 15.03L38.09 7L38.74 7Z', 'color-mix(in srgb, var(--motif-logo-roof) 34%, var(--motif-logo-roof-low))'],
  ['M47.72 15.03L47.06 15.15L37.44 7.12L38.09 7Z', 'color-mix(in srgb, var(--motif-logo-roof) 54%, var(--motif-logo-roof-low))'],
  ['M47.06 15.15L46.41 15.38L36.79 7.35L37.44 7.12Z', 'color-mix(in srgb, var(--motif-logo-roof) 73%, var(--motif-logo-roof-low))'],
  ['M46.41 15.38L45.79 15.72L36.17 7.69L36.79 7.35Z', 'color-mix(in srgb, var(--motif-logo-roof) 91%, var(--motif-logo-roof-low))'],
  ['M45.79 15.72L45.21 16.15L35.59 8.13L36.17 7.69ZM45.21 16.15L44.7 16.67L35.08 8.65L35.59 8.13ZM44.7 16.67L44.27 17.26L34.64 9.23L35.08 8.65ZM44.27 17.26L37.73 27.58L28.1 19.55L34.64 9.23ZM37.73 27.58L37.6 27.75L27.98 19.72L28.1 19.55ZM37.6 27.75L37.45 27.9L27.83 19.88L27.98 19.72ZM37.45 27.9L37.28 28.03L27.66 20.01L27.83 19.88Z', 'var(--motif-logo-roof)'],
  ['M37.28 28.03L37.1 28.13L27.48 20.11L27.66 20.01Z', 'color-mix(in srgb, var(--motif-logo-roof) 93%, var(--motif-logo-roof-low))'],
  ['M37.1 28.13L36.91 28.21L27.28 20.18L27.48 20.11Z', 'color-mix(in srgb, var(--motif-logo-roof) 74%, var(--motif-logo-roof-low))'],
  ['M36.91 28.21L36.72 28.24L27.09 20.22L27.28 20.18Z', 'color-mix(in srgb, var(--motif-logo-roof) 56%, var(--motif-logo-roof-low))'],
  ['M36.72 28.24L36.52 28.25L26.9 20.22L27.09 20.22Z', 'color-mix(in srgb, var(--motif-logo-roof) 37%, var(--motif-logo-roof-low))'],
  ['M36.52 28.25L36.34 28.22L26.72 20.19L26.9 20.22Z', 'color-mix(in srgb, var(--motif-logo-roof) 18%, var(--motif-logo-roof-low))'],
  ['M36.34 28.22L36.17 28.16L26.55 20.13L26.72 20.19Z', 'color-mix(in srgb, var(--motif-logo-roof) 1%, var(--motif-logo-roof-low))'],
  ['M36.17 28.16L36.02 28.06L26.4 20.04L26.55 20.13ZM28.92 19.8L28.41 19.49L18.79 11.46L19.3 11.78Z', 'var(--motif-logo-roof-low)'],
  ['M28.41 19.49L27.83 19.28L18.21 11.25L18.79 11.46Z', 'color-mix(in srgb, var(--motif-logo-roof) 2%, var(--motif-logo-roof-low))'],
  ['M27.83 19.28L27.21 19.19L17.59 11.16L18.21 11.25Z', 'color-mix(in srgb, var(--motif-logo-roof) 20%, var(--motif-logo-roof-low))'],
  ['M27.21 19.19L26.56 19.21L16.94 11.19L17.59 11.16Z', 'color-mix(in srgb, var(--motif-logo-roof) 38%, var(--motif-logo-roof-low))'],
  ['M26.56 19.21L25.91 19.35L16.28 11.33L16.94 11.19Z', 'color-mix(in srgb, var(--motif-logo-roof) 57%, var(--motif-logo-roof-low))'],
  ['M25.91 19.35L25.26 19.61L15.64 11.58L16.28 11.33Z', 'color-mix(in srgb, var(--motif-logo-roof) 77%, var(--motif-logo-roof-low))'],
  ['M25.26 19.61L24.65 19.97L15.02 11.94L15.64 11.58Z', 'color-mix(in srgb, var(--motif-logo-roof) 95%, var(--motif-logo-roof-low))'],
  ['M24.65 19.97L24.08 20.42L14.46 12.4L15.02 11.94ZM24.08 20.42L23.59 20.96L13.96 12.93L14.46 12.4ZM23.59 20.96L23.17 21.55L13.55 13.53L13.96 12.93ZM23.17 21.55L16.98 31.97L7.36 23.95L13.55 13.53ZM16.98 31.97L16.62 32.72L7 24.69L7.36 23.95ZM16.62 32.72L16.4 33.5L6.77 25.47L7 24.69Z', 'var(--motif-logo-roof)'],
  ['M16.4 33.5L16.32 34.28L6.7 26.25L6.77 25.47ZM16.32 34.28L16.32 57L6.7 48.97L6.7 26.25Z', 'var(--motif-logo-side)'],
];

export const LOGO_FRONT =
  'M16.32 34.28L16.32 57L57.3 48.87L57.3 26.15L57.23 25.4L57 24.71L56.64 24.1L50.45 16.14L50.04 15.71L49.54 15.37L48.98 15.14L48.36 15.03L47.72 15.03L47.06 15.15L46.41 15.38L45.79 15.72L45.21 16.15L44.7 16.67L44.27 17.26L37.73 27.58L37.6 27.75L37.45 27.9L37.28 28.03L37.1 28.13L36.91 28.21L36.72 28.24L36.52 28.25L36.34 28.22L36.17 28.16L36.02 28.06L35.9 27.94L29.36 20.22L28.92 19.8L28.41 19.49L27.83 19.28L27.21 19.19L26.56 19.21L25.91 19.35L25.26 19.61L24.65 19.97L24.08 20.42L23.59 20.96L23.17 21.55L16.98 31.97L16.62 32.72L16.4 33.5Z';

/** Each room: its door, and behind it the floor and the back wall. */
export const LOGO_ROOMS = [
  {
    door: 'M30.87 33.05L30.86 33.05L27.81 29.44L27.61 29.25L27.38 29.11L27.12 29.02L26.84 28.98L26.55 28.99L26.26 29.05L25.97 29.17L25.69 29.33L25.44 29.53L25.21 29.77L25.02 30.04L23.07 33.33L22.91 33.67L22.81 34.02L22.77 34.37L22.77 55.72L33.59 53.57L33.59 35.73L33.56 35.43L33.48 35.15L33.35 34.9L33.18 34.68L32.96 34.51L32.71 34.39L32.54 34.32L32.54 34.32L31.54 33.7L31.54 33.7Z',
    floor: 'M22.77 55.72L33.59 53.57L29.16 49.88L18.34 52.03Z',
    wall: 'M26.44 29.36L26.44 29.36L23.38 25.75L23.19 25.56L22.96 25.42L22.7 25.33L22.42 25.29L22.12 25.3L21.83 25.36L21.54 25.48L21.26 25.64L21.01 25.84L20.78 26.08L20.6 26.35L18.64 29.64L18.48 29.98L18.38 30.33L18.34 30.68L18.34 52.03L29.16 49.88L29.16 32.04L29.13 31.74L29.05 31.46L28.93 31.21L28.75 30.99L28.54 30.82L28.29 30.7L28.12 30.63L28.11 30.63L27.11 30.01L27.11 30Z',
  },
  {
    door: 'M42.09 31.6L42.09 31.6L41.08 32.63L41.08 32.63L40.91 32.76L40.66 32.98L40.45 33.24L40.27 33.53L40.14 33.83L40.06 34.14L40.04 34.45L40.04 52.3L50.85 50.15L50.85 28.8L50.82 28.46L50.72 28.15L50.55 27.88L48.6 25.37L48.41 25.17L48.19 25.02L47.93 24.92L47.66 24.86L47.37 24.86L47.07 24.92L46.78 25.02L46.5 25.18L46.24 25.37L46.01 25.61L45.82 25.87L42.76 30.69L42.76 30.69Z',
    floor: 'M40.04 52.3L50.85 50.15L46.42 46.46L35.61 48.6Z',
    wall: 'M37.66 27.91L37.66 27.91L36.66 28.94L36.65 28.94L36.48 29.07L36.23 29.29L36.02 29.55L35.84 29.83L35.72 30.14L35.64 30.45L35.61 30.76L35.61 48.6L46.42 46.46L46.42 25.11L46.39 24.77L46.29 24.46L46.13 24.19L44.17 21.67L43.99 21.48L43.76 21.33L43.51 21.22L43.23 21.17L42.94 21.17L42.65 21.23L42.35 21.33L42.07 21.48L41.81 21.68L41.58 21.91L41.39 22.18L38.33 27L38.33 27Z',
  },
] as const;

/** The ball at rest on the floor of the second room, and its shadow. The style sheet rolls both from here. */
export const LOGO_BALL = { x: 44.67, y: 44.76, r: 4.73 } as const;
export const LOGO_BALL_SHADOW = 'M49.61 48.1L49.91 48.49L49.9 48.9L49.6 49.32L49.03 49.7L48.22 50.03L47.23 50.29L46.13 50.45L44.99 50.5L43.89 50.45L42.91 50.29L42.11 50.04L41.54 49.7L41.25 49.32L41.25 48.91L41.55 48.49L42.12 48.11L42.93 47.78L43.92 47.52L45.02 47.36L46.16 47.31L47.26 47.36L48.24 47.52L49.05 47.77Z';
