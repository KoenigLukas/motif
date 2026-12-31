import { Fragment, useMemo, useRef } from 'react';
import { useIntl } from 'react-intl';
import type { LogEntry } from '../../api';
import { Button } from '../../components';
import { formatLineTime } from '../shared/format';
import { LogLevel } from '../shared/LogLevel';
import { foldRepeats, logSourceName, splitAtMatches } from './logText';
import styles from './AdminLogs.module.css';

/** Scrolled this little, somebody still looks at the newest lines. */
const AT_TOP_PX = 24;

export interface LogLinesProps {
  /** Newest first. */
  readonly lines: readonly LogEntry[];
  readonly names: ReadonlyMap<string, string>;
  /** Words to mark in the text. */
  readonly search?: string | undefined;
  /** They answer the filters of before. */
  readonly isOld: boolean;
  /** How many lines came since these. */
  readonly newer: number;
  readonly onScroll: (isAtTop: boolean) => void;
}

/** Log lines of all parts. The text is foreign: it goes in as plain text only, never as markup or a link (FR-APP-015). */
export function LogLines({ lines, names, search = '', isOld, newer, onScroll }: LogLinesProps) {
  const intl = useIntl();
  const rows = useMemo(() => foldRepeats(lines), [lines]);
  const marked = (text: string) => splitAtMatches(text, search).map((part, i) => (part.isMatch ? <mark key={i}>{part.text}</mark> : <Fragment key={i}>{part.text}</Fragment>));
  const boxRef = useRef<HTMLDivElement>(null);
  const showNewest = () => {
    const box = boxRef.current;
    if (!box) return;
    box.scrollTop = 0;
    box.focus({ preventScroll: true }); // the button goes away
    onScroll(true);
  };
  return (
    <div className={styles.frame}>
      {newer > 0 ? (
        <Button variant="primary" className={styles.newer ?? ''} onPress={showNewest}>
          {intl.formatMessage({ id: 'admin.logs.new' }, { count: newer })}
        </Button>
      ) : null}
      <div
        ref={boxRef}
        // A scrollable region must be focusable so keyboard users can scroll it, as in SpeakerLogList.
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        tabIndex={0}
        role="region"
        aria-label={intl.formatMessage({ id: 'admin.logs.title' })}
        className={styles.box}
        onScroll={(event) => onScroll(event.currentTarget.scrollTop <= AT_TOP_PX)}
      >
        <ol className={styles.lines} aria-label={intl.formatMessage({ id: 'admin.logs.title' })} aria-busy={isOld}>
          {rows.map(({ line, count }, i) => (
            <li key={`${line.cursor} ${line.source} ${i}`}>
              <time dateTime={line.at}>{formatLineTime(intl, line.at)}</time>
              <LogLevel level={line.level} />
              <span className={styles.source}>{logSourceName(intl, line, names)}</span>
              <div className={styles.text}>
                {marked(line.text)}
                {count > 1 ? <span className={styles.count}>{intl.formatMessage({ id: 'admin.logs.repeated' }, { count })}</span> : null}
                {line.component || line.details ? (
                  <p className={styles.more}>{marked([line.component, line.details].filter(Boolean).join('  '))}</p>
                ) : null}
              </div>
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}
