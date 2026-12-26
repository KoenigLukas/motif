import { useIntl } from 'react-intl';
import { Alert, Link, SectionPane, SkeletonList } from '../../components';
import { apiErrorTexts } from '../../errors';
import { SpeakerLogList } from './SpeakerLogList';
import { useSpeakerLogs } from './useSpeakerLogs';
import styles from './SpeakerDetail.module.css';

/** The pane shows this many of the newest lines; the log page has the rest. */
export const PANE_LINES = '20';

/**
 * The pane "Log" of a speaker's page, for administrators (CD3 SK-24): the last 20 lines, and "All entries" opens
 * the log page. It reads once; the page has Refresh. A speaker that is gone or an administrator right that is
 * gone is the page's own concern (its reads answer 404 or 403), so this pane then shows nothing.
 */
export function SpeakerLogPane({ speakerId, speakerName }: { readonly speakerId: string; readonly speakerName: string }) {
  const intl = useIntl();
  const { logs, isGone, load } = useSpeakerLogs(speakerId, PANE_LINES);
  if (isGone) {
    return null;
  }
  return (
    <SectionPane
      title={intl.formatMessage({ id: 'speakers.log.title' })}
      tool={
        <Link variant="onPane" href={`/speakers/${speakerId}/logs`}>
          {intl.formatMessage({ id: 'speakers.log.all' })}
        </Link>
      }
    >
      {logs.status === 'loading' ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'speakers.logs.loadingStatus' })}
          slowMessage={intl.formatMessage({ id: 'speakers.logs.slowLoad' })}
          rows={3}
          onRetry={() => load(PANE_LINES, true)}
        />
      ) : logs.status === 'error' ? (
        <Alert
          variant="danger"
          title={apiErrorTexts(intl, logs.error).message}
          body={apiErrorTexts(intl, logs.error).recovery ?? undefined}
          action={{ label: intl.formatMessage({ id: 'common.action.retry' }), onPress: () => load(PANE_LINES, true) }}
        />
      ) : logs.lines.length === 0 ? (
        <p className={styles.muted}>{intl.formatMessage({ id: 'speakers.logs.empty' }, { name: speakerName })}</p>
      ) : (
        <SpeakerLogList lines={logs.lines} label={intl.formatMessage({ id: 'speakers.logs.regionLabel' }, { name: speakerName })} />
      )}
    </SectionPane>
  );
}
