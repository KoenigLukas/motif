import { useLayoutEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import { AlertErrorIcon, AlertInfoIcon, AlertWarningIcon } from '../../icons';
import { joinClasses } from '../../components/classNames';
import styles from './SpeakerDetail.module.css';

export interface LogLine {
  /** Already formatted time text. */
  readonly time: string;
  readonly level: 'debug' | 'info' | 'warning' | 'error';
  /** Untrusted. Shown as plain text only: never HTML, never a link (FR-APP-015). */
  readonly message: string;
}

export interface SpeakerLogListProps {
  /** Newest last. A new array is a new read: the view goes to its end. */
  readonly lines: readonly LogLine[];
  /** Accessible name, for example "Log lines of Kitchen". */
  readonly label: string;
  /** On the page of its own it is as tall as the window allows. */
  readonly isTall?: boolean;
}

/**
 * Recent log lines, newest last: time, level and text, bounded in height and scrolled to the end after each
 * read. A focusable region, so keyboard users can scroll it. The level has its glyph and its word beside the
 * colour. The text goes in as React text, which is escaped; nothing is parsed as markup.
 */
export function SpeakerLogList({ label, lines, isTall = false }: SpeakerLogListProps) {
  const intl = useIntl();
  const ref = useRef<HTMLDivElement>(null);

  // Its own scroll position only: the page around it stays where it is.
  useLayoutEffect(() => {
    const node = ref.current;
    if (node) {
      node.scrollTop = node.scrollHeight;
    }
  }, [lines]);

  return (
    <div
      ref={ref}
      // A scrollable region must be focusable so keyboard users can scroll it (CD3, components.md log viewer).
      // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
      tabIndex={0}
      role="region"
      aria-label={label}
      className={joinClasses(styles.log, isTall && styles.logTall)}
    >
      <ol className={styles.logLines} aria-label={label}>
        {lines.map(({ time, level, message }, index) => (
          <li key={index} data-level={level}>
            <time>{time}</time>
            <span className={styles.logLevel}>
              {level === 'error' ? <AlertErrorIcon size="sm" /> : null}
              {level === 'warning' ? <AlertWarningIcon size="sm" /> : null}
              {level === 'info' || level === 'debug' ? <AlertInfoIcon size="sm" /> : null}
              {intl.formatMessage({ id: `components.logViewer.level.${level}` as const })}
            </span>
            <span>{message}</span>
          </li>
        ))}
      </ol>
    </div>
  );
}
