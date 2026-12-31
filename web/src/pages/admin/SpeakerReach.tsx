import { useId } from 'react';
import { useIntl } from 'react-intl';
import type { MonitoringRange, Schemas } from '../../api';
import { Link } from '../../components';
import { joinClasses } from '../../components/classNames';
import { logsHref } from './logText';
import { reachRuns, reachShare } from './monitoringText';
import styles from './AdminMonitoring.module.css';

export interface SpeakerReachProps {
  readonly courses: readonly Schemas['SpeakerCourse'][];
  readonly names: ReadonlyMap<string, string>;
  readonly range: MonitoringRange;
  readonly hasLogs: boolean;
}

/** A strip for each speaker: when it could be reached. The one with the most outages comes first. */
export function SpeakerReach({ courses, names, range, hasLogs }: SpeakerReachProps) {
  const intl = useIntl();
  const id = useId();
  const rows = courses
    .map(({ speakerId, values }) => ({ speakerId, runs: reachRuns(values), share: reachShare(values), name: names.get(speakerId) ?? intl.formatMessage({ id: 'admin.logs.source.speaker' }) }))
    .sort((a, b) => (a.share ?? 2) - (b.share ?? 2) || a.name.localeCompare(b.name, intl.locale));
  // Rounded down: 100% means never away.
  const percent = (share: number) => intl.formatNumber(Math.floor(share * 1000) / 1000, { style: 'percent', maximumFractionDigits: share > 0.9 && share < 1 ? 1 : 0 });
  return (
    <figure className={joinClasses(styles.chart, styles.wide)} aria-labelledby={id}>
      <figcaption className={styles.chartHead}>
        <span id={id} className={styles.chartTitle}>{intl.formatMessage({ id: 'admin.monitoring.reach' })}</span>
        <span className={styles.chartNote}>{intl.formatMessage({ id: 'admin.monitoring.reach.note' })}</span>
      </figcaption>
      <ul className={styles.reachRows}>
        {rows.map(({ speakerId, name, runs, share }) => (
          <li key={speakerId} className={styles.reachRow}>
            <Link href={hasLogs ? logsHref({ range, speakerId }) : `/speakers/${speakerId}`} className={styles.reachName}>{name}</Link>
            <span className={styles.reachShare}>{share === null ? intl.formatMessage({ id: 'admin.monitoring.chart.none' }) : percent(share)}</span>
            <span className={styles.reachStrip} aria-hidden="true">
              {runs.map((run, i) => <i key={i} data-reach={run.reach} style={{ flexGrow: run.steps, flexBasis: 0 }} />)}
            </span>
          </li>
        ))}
      </ul>
    </figure>
  );
}
