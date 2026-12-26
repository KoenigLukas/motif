import { useId, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { AlertInfoIcon, AlertSuccessIcon, AlertWarningIcon, OfflineIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './PreStartSummary.module.css';

export interface PreStartSummaryProps {
  /** Names of the members that will play and are not busy elsewhere. */
  willPlay: string[];
  /** Names of offline members that will be skipped (FR-PLAY-006). */
  skipped?: string[];
  /** Names of members already playing in another session (a hint; the server decides). */
  busy?: string[];
  /** A single speaker: "Deck. Online." instead of "Plays on N speakers". */
  isSingleSpeaker?: boolean;
  /** Hides the final Bluetooth line, for a source that is not Bluetooth. */
  hideSourceLine?: boolean;
  className?: string;
}

function names(list: string[]): string {
  return list.join(', ');
}

/** "What will play" section of the play sheet (start-playback SP-7): one icon-and-text line per fact. */
export function PreStartSummary({
  willPlay,
  skipped = [],
  busy = [],
  isSingleSpeaker = false,
  hideSourceLine = false,
  className,
}: PreStartSummaryProps) {
  const intl = useIntl();
  const headingId = useId();
  const lines: { key: string; tone: string; icon: ReactNode; text: string }[] = [];

  if (willPlay.length > 0) {
    lines.push({
      key: 'ok',
      tone: styles.ok ?? '',
      icon: <AlertSuccessIcon size="sm" />,
      text: isSingleSpeaker
        ? intl.formatMessage({ id: 'components.preStart.okSingle' }, { name: willPlay[0] })
        : intl.formatMessage(
            { id: 'components.preStart.okMany' },
            { count: willPlay.length, names: names(willPlay) },
          ),
    });
  }
  if (skipped.length > 0) {
    lines.push({
      key: 'skip',
      tone: styles.skip ?? '',
      icon: <OfflineIcon size="sm" />,
      text: isSingleSpeaker
        ? intl.formatMessage({ id: 'components.preStart.skipSingle' }, { name: skipped[0] })
        : intl.formatMessage(
            { id: 'components.preStart.skipMany' },
            { count: skipped.length, names: names(skipped) },
          ),
    });
  }
  if (busy.length > 0) {
    lines.push({
      key: 'busy',
      tone: styles.busy ?? '',
      icon: <AlertWarningIcon size="sm" />,
      text: intl.formatMessage({ id: 'components.preStart.busy' }, { names: names(busy) }),
    });
  }
  if (!hideSourceLine) {
    lines.push({
      key: 'next',
      tone: styles.next ?? '',
      icon: <AlertInfoIcon size="sm" />,
      text: intl.formatMessage({ id: 'components.preStart.next' }),
    });
  }

  return (
    <section aria-labelledby={headingId} className={joinClasses(styles.summary, className)}>
      <h3 id={headingId} className={styles.heading}>
        {intl.formatMessage({ id: 'components.preStart.heading' })}
      </h3>
      <ul className={styles.lines}>
        {lines.map((line) => (
          <li key={line.key} className={joinClasses(styles.line, line.tone)}>
            <span className={styles.icon} aria-hidden="true">
              {line.icon}
            </span>
            <span>{line.text}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
