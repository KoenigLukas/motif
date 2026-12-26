import { hueProps } from '../theme/light/hueProps';
import { joinClasses } from './classNames';
import styles from './SpeakerCabinet.module.css';

export type SpeakerCabinetSize = 'sm' | 'md' | 'lg';

export interface SpeakerCabinetProps {
  /** 1 rem (sm), 1.4 rem (md, a row's leading element) or 2 rem (lg, an empty state). */
  size?: SpeakerCabinetSize;
  /** The hue of its room, or its own without one (`usePlaceHue`); gray without. Not seen where music plays. */
  hue?: number | null;
  className?: string;
}

/**
 * The drawn speaker cabinet: the one look of a speaker wherever one is shown (FEAT-111, rule R2,
 * web/design/components.md "Entity icons"). An upright box with a small and a large cone; always
 * decorative, so the name beside it carries the meaning.
 */
export function SpeakerCabinet({ size = 'md', hue = null, className }: SpeakerCabinetProps) {
  return (
    <span
      {...hueProps(hue)}
      className={joinClasses(styles.cabinet, styles[size], className)}
      aria-hidden="true"
      data-entity="speaker"
      data-speaker-cabinet=""
    />
  );
}
