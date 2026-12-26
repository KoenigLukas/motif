import { useIntl } from 'react-intl';
import { useParams } from 'react-router';
import { callApi, callWithApi, type Speaker } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { useSession } from '../../session/SessionContext';
import { Alert, Button, PageHeader, SectionPane, Select, SkeletonList } from '../../components';
import { apiErrorTexts, type NormalizedApiError, isMissingError } from '../../errors';
import { useResource } from '../../hooks/useResource';
import { usePageTitle } from '../../hooks/usePageTitle';
import styles from './SpeakerDetail.module.css';
import { MissingSpeaker } from './SpeakerDetailPage';
import { SpeakerLogList } from './SpeakerLogList';
import { useSpeakerLogs } from './useSpeakerLogs';

const COUNTS = [100, 200, 500, 1000];
const DEFAULT_COUNT = '200';

/**
 * /speakers/:speakerId/logs, administrators only (CD3 SK-24 to SK-28, E12, E13). The route is
 * wrapped in AdminOnly, so a lost administrator right (a `rights` event re-reads getMe) removes
 * this view and the log text with it. No event exists for logs: the view changes only on Refresh
 * or a new line count. Log lines are held in component state only.
 */
export function SpeakerLogsPage() {
  const { speakerId } = useParams<{ speakerId: string }>();
  if (!speakerId || !UUID_PATTERN.test(speakerId)) {
    return <MissingSpeaker />;
  }
  return <SpeakerLogs key={speakerId} speakerId={speakerId} />;
}

function SpeakerLogs({ speakerId }: { readonly speakerId: string }) {
  const { api } = useSession();
  const intl = useIntl();
  const { logs, limit, refreshing, refreshError, isGone, load } = useSpeakerLogs(speakerId, DEFAULT_COUNT);

  const speakerResource = useResource<Speaker>(async (signal) => {
    return callWithApi(api, (client) =>
      callApi(() =>
        client.client.GET('/speakers/{speakerId}', { params: { path: { speakerId } }, signal }),
      ),
    );
  });

  const speakerState = speakerResource.state;
  const speaker = speakerState.status === 'ready' ? speakerState.data : null;
  const notFound =
    isGone ||
    (speakerState.status === 'error' && isMissingError(speakerState.error));

  usePageTitle(
    notFound
      ? intl.formatMessage({ id: 'speakers.detail.notFoundTitle' })
      : speaker
        ? intl.formatMessage({ id: 'speakers.logs.docTitle' }, { name: speaker.name })
        : intl.formatMessage({ id: 'speakers.logs.docTitleLoading' }),
  );

  if (notFound) {
    return <MissingSpeaker />;
  }

  const initialError = logs.status === 'error' ? logs.error : null;
  const headError = speakerState.status === 'error' ? speakerState.error : null;
  const name = speaker?.name ?? intl.formatMessage({ id: 'speakers.logs.thisSpeaker' });
  const countOptions = COUNTS.map((count) => ({
    id: String(count),
    label: intl.formatMessage({ id: 'speakers.logs.countOption' }, { count }),
  }));

  function failureAlert(error: NormalizedApiError, onRetry: () => void) {
    const tooMany = error.kind !== 'network' && error.status === 400;
    return (
      <Alert
        variant="danger"
        title={tooMany ? intl.formatMessage({ id: 'speakers.logs.tooMany' }) : apiErrorTexts(intl, error).message}
        body={tooMany ? undefined : (apiErrorTexts(intl, error).recovery ?? undefined)}
        details={tooMany ? undefined : (apiErrorTexts(intl, error).detailsText ?? undefined)}
        action={
          tooMany
            ? undefined
            : { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: onRetry }
        }
      />
    );
  }

  return (
    <div className={styles.page}>
      <PageHeader
        back={{ to: `/speakers/${speakerId}`, label: speaker?.name ?? intl.formatMessage({ id: 'speakers.detail.fallbackTitle' }) }}
        title={
          speaker
            ? intl.formatMessage({ id: 'speakers.logs.title' }, { name: speaker.name })
            : intl.formatMessage({ id: 'speakers.log.title' })
        }
      />
      {headError ? failureAlert(headError, speakerResource.retry) : null}
      {initialError ? failureAlert(initialError, () => void load(limit, true)) : null}
      {logs.status === 'loading' ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'speakers.logs.loadingStatus' })}
          slowMessage={intl.formatMessage({ id: 'speakers.logs.slowLoad' })}
          rows={3}
          onRetry={() => void load(limit, true)}
        />
      ) : null}

      {logs.status === 'ready' ? (
        <SectionPane
          title={intl.formatMessage({ id: 'speakers.log.title' })}
          tool={
            <div className={styles.logTools}>
              <Select
                label={intl.formatMessage({ id: 'speakers.logs.lineCount' })}
                isLabelHidden
                options={countOptions}
                value={limit}
                auto
                onChange={(value) => {
                  void load(value, false);
                }}
              />
              <Button variant="onPane" isPending={refreshing} onPress={() => void load(limit, false)}>
                {intl.formatMessage({
                  id: refreshing ? 'speakers.logs.refreshing' : 'common.action.refresh',
                })}
              </Button>
            </div>
          }
        >
          {refreshError ? failureAlert(refreshError, () => void load(limit, false)) : null}
          {speaker && !speaker.online ? (
            <p className={styles.muted}>
              {intl.formatMessage({ id: 'speakers.logs.offlineNote' }, { name: speaker.name })}
            </p>
          ) : null}
          {logs.lines.length === 0 ? (
            <p className={styles.muted}>{intl.formatMessage({ id: 'speakers.logs.empty' }, { name })}</p>
          ) : (
            <>
              <SpeakerLogList
                lines={logs.lines}
                label={intl.formatMessage({ id: 'speakers.logs.regionLabel' }, { name })}
                isTall
              />
              <p className={styles.muted} role="status">
                {intl.formatMessage({ id: 'speakers.logs.showing' }, { count: logs.lines.length })}
              </p>
            </>
          )}
        </SectionPane>
      ) : null}
    </div>
  );
}
