import { useId, useMemo } from 'react';
import { fnv1a } from '../theme/hue';
import { joinClasses } from './classNames';
import styles from './SoundWave.module.css';

export interface SoundWaveProps {
  /** The same seed (a session's ID) always draws the same wave. */
  readonly seed: string;
  /** `moving` while sound plays, `still` while it is paused, `flat` (a dotted line) while nothing sounds yet. */
  readonly state?: 'moving' | 'still' | 'flat';
  readonly className?: string;
}

const BARS = 40;
const PITCH = 7;
/** The width of one pattern tile in px; the wave travels exactly this far, so its loop has no seam. */
const TILE = BARS * PITCH;
const HEIGHT = 32;

/**
 * The sound of a playback as a travelling wave (ADR 0119): it fills free room on the playback bar and on a
 * playing card. One element moves, by `transform` only. Decorative; the text beside it says the state.
 */
export function SoundWave({ seed, state = 'moving', className }: SoundWaveProps) {
  const id = useId();
  const heights = useMemo(
    () =>
      Array.from({ length: BARS }, (_, index) => {
        // Two slow swells of whole periods (so the tile repeats) and a grain of the seed's own.
        const angle = (index / BARS) * 2 * Math.PI;
        const swell = 0.5 + 0.28 * Math.sin(2 * angle + (fnv1a(seed) % 7)) + 0.16 * Math.sin(5 * angle);
        const grain = ((fnv1a(`${seed}:${index}`) >>> 6) % 100) / 100;
        return Math.round(4 + (HEIGHT - 4) * Math.min(1, Math.max(0.06, swell * (0.45 + 0.75 * grain))));
      }),
    [seed],
  );
  return (
    <span className={joinClasses(styles.wave, className)} data-sound-wave={state} aria-hidden="true">
      <svg className={styles.strip} focusable="false">
        <pattern id={id} width={TILE} height={HEIGHT} patternUnits="userSpaceOnUse">
          {heights.map((own, index) => {
            const height = state === 'flat' ? 3 : own;
            return <rect key={index} x={index * PITCH + 2} y={(HEIGHT - height) / 2} width="3" height={height} rx="1.5" />;
          })}
        </pattern>
        <rect width="100%" height={HEIGHT} fill={`url(#${id})`} />
      </svg>
    </span>
  );
}
