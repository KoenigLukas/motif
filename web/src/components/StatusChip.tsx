import type { HTMLAttributes, ReactNode } from 'react';
import { joinClasses } from './classNames';
import styles from './StatusChip.module.css';
import vhStyles from './visuallyHidden.module.css';

/** `md` everywhere a status is shown; `sm` where space is tight, such as the playback bar. */
export type StatusChipSize = 'sm' | 'md';

/**
 * The colour family of a status: the fill of a label, the lamp colour of a signal.
 */
export type StatusChipTone = 'playing' | 'success' | 'info' | 'neutral' | 'warning' | 'danger';

export interface StatusChipProps extends Omit<HTMLAttributes<HTMLSpanElement>, 'children'> {
  /** The status glyph; decorative, the label carries the meaning (A20). */
  icon: ReactNode;
  label: ReactNode;
  tone?: StatusChipTone;
  size?: StatusChipSize;
  /** `signal`: a round lamp and a word, for a live state (ADR 0119); `label` (default): a soft tag for roles and rights. */
  look?: 'signal' | 'label';
  /** The signal's lamp when no tone lights it: `on` (Online, Ready) or `off` (Offline). */
  lamp?: 'on' | 'off';
  /** Only the lamp is drawn: a normal state (Online, Playing) needs no word. The word stays as text for a screen reader and as a tooltip (ADR 0119). */
  quiet?: boolean;
}

/**
 * The one status chip (web/design/components.md "Signals and labels", ADR 0119): glyph and
 * text. Each status has one look on every surface, so its contrast never depends on the light of the song.
 */
export function StatusChip({ icon, label, tone, size = 'md', look = 'label', lamp, quiet = false, className, ...rest }: StatusChipProps) {
  return (
    <span
      className={joinClasses(styles.chip, styles[size], tone ? styles[tone] : undefined, look === 'signal' && styles.signal, className)}
      data-lamp={lamp}
      data-chip={look}
      data-tone={tone}
      data-quiet={quiet ? '' : undefined}
      title={quiet && typeof label === 'string' ? label : undefined}
      {...rest}
    >
      <span aria-hidden="true" className={styles.icon}>
        {icon}
      </span>
      <span className={quiet ? vhStyles.visuallyHidden : undefined}>{label}</span>
    </span>
  );
}
