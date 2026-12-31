import { useIntl } from 'react-intl';
import type { MonitoringRange } from '../../api';
import { Link } from '../../components';
import { logSourceName, logsHref, problemLevel, type LogProblems } from './logText';
import styles from './AdminMonitoring.module.css';

export interface LogProblemLinksProps {
  readonly problems: readonly LogProblems[];
  readonly names: ReadonlyMap<string, string>;
  readonly range: MonitoringRange;
}

/** Who wrote warnings and errors; each name opens exactly these lines. */
export function LogProblemLinks({ problems, names, range }: LogProblemLinksProps) {
  const intl = useIntl();
  return (
    <ul className={styles.names}>
      {problems.map(({ source, speakerId, warnings, errors }) => (
        <li key={speakerId ?? source}>
          <Link href={logsHref({ range, level: problemLevel({ errors }), ...(speakerId ? { speakerId } : { source }) })}>
            {intl.formatMessage({ id: 'admin.logs.problems.of' }, { name: logSourceName(intl, { source, ...(speakerId ? { speakerId } : {}) }, names), errors, warnings })}
          </Link>
        </li>
      ))}
    </ul>
  );
}
