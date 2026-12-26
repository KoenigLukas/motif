import { useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MediaPathTest } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Button, ErrorAlert, SettingRow } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { AlertErrorIcon, AlertInfoIcon, AlertSuccessIcon, AlertWarningIcon } from '../../icons';
import type { MessageId } from '../../i18n';
import { formatIsoDateTime } from '../shared/format';
import { useLateNotice } from '../shared/useLateNotice';
import { lateTitle } from './lateTitle';
import styles from './SpeakerDetail.module.css';

interface Outcome {
  /** What the stage came to: shown with a glyph and the word, never by colour alone. */
  readonly badge: 'success' | 'danger' | 'warning' | 'neutral';
  readonly label: MessageId;
  /** What to check, for a failed stage only. */
  readonly hint?: MessageId;
}

type Stage = 'controlChannel' | 'mediaPort' | 'mediaClient' | 'engineVersions';

/** One entry per enum value of the contract: a new value is a type error here. */
const OUTCOMES: { readonly [S in Stage]: Readonly<Record<MediaPathTest[S], Outcome>> } = {
  controlChannel: {
    reachable: { badge: 'success', label: 'speakers.mediaPath.reachable' },
    unreachable: { badge: 'danger', label: 'speakers.mediaPath.unreachable', hint: 'speakers.mediaPath.hint.unreachable' },
    timeout: { badge: 'danger', label: 'speakers.mediaPath.timeout', hint: 'speakers.mediaPath.hint.timeout' },
    authentication_failed: {
      badge: 'danger',
      label: 'speakers.mediaPath.authenticationFailed',
      hint: 'speakers.mediaPath.hint.authenticationFailed',
    },
    invalid_answer: { badge: 'danger', label: 'speakers.mediaPath.invalidAnswer', hint: 'speakers.mediaPath.hint.invalidAnswer' },
  },
  mediaPort: {
    reachable: { badge: 'success', label: 'speakers.mediaPath.reachable' },
    unreachable: { badge: 'danger', label: 'speakers.mediaPath.unreachable', hint: 'speakers.mediaPath.hint.mediaPort' },
    timeout: { badge: 'danger', label: 'speakers.mediaPath.timeout', hint: 'speakers.mediaPath.hint.mediaPort' },
    not_tested: { badge: 'neutral', label: 'speakers.mediaPath.notTested' },
  },
  mediaClient: {
    connected: { badge: 'success', label: 'speakers.mediaPath.connected' },
    not_connected: { badge: 'danger', label: 'speakers.mediaPath.notConnected', hint: 'speakers.mediaPath.hint.notConnected' },
    not_tested: { badge: 'neutral', label: 'speakers.mediaPath.notTested' },
    unknown: { badge: 'neutral', label: 'speakers.mediaPath.unknown' },
  },
  engineVersions: {
    match: { badge: 'success', label: 'speakers.mediaPath.match' },
    mismatch: { badge: 'warning', label: 'speakers.mediaPath.mismatch', hint: 'speakers.mediaPath.hint.mismatch' },
    unknown: { badge: 'neutral', label: 'speakers.mediaPath.unknown' },
  },
};

const GLYPH = {
  success: AlertSuccessIcon,
  danger: AlertErrorIcon,
  warning: AlertWarningIcon,
  neutral: AlertInfoIcon,
} as const;

export interface SpeakerConnectionRowProps {
  readonly speakerId: string;
  readonly speakerName: string;
  /**
   * The last heartbeat the server holds (administrators only), shown under the title while the speaker is
   * online; offline it stands in the hero. `undefined` leaves it out.
   */
  readonly heartbeat?: string | null | undefined;
}

/**
 * The row "Check the connection" (CD3 SK-30, E18; NFR-AUDIO-002, ADR 0120), for administrators: a silent test of
 * the way to the speaker. The result opens under the row, stage by stage, with what to check. It lives in this
 * component only, so leaving the page drops it; a refusal that comes after that is told as a toast.
 */
export function SpeakerConnectionRow({ speakerId, speakerName, heartbeat }: SpeakerConnectionRowProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const late = useLateNotice();
  const [isTesting, setIsTesting] = useState(false);
  const [result, setResult] = useState<MediaPathTest | null>(null);
  const [error, setError] = useState<NormalizedApiError | null>(null);

  async function test() {
    if (!api || isTesting) {
      return;
    }
    setIsTesting(true);
    setResult(null);
    setError(null);
    const answer = await callApi(() =>
      api.client.POST('/speakers/{speakerId}/media-path-test', { params: { path: { speakerId } } }),
    );
    setIsTesting(false);
    if (answer.ok) {
      setResult(answer.data);
      return;
    }
    if (late.isHere()) {
      setError(answer.error);
    } else {
      late.tell({
        variant: 'danger',
        title: lateTitle(intl, speakerName, apiErrorTexts(intl, answer.error).message),
      });
    }
    if (answer.error.code === 'forbidden') {
      // The right may be gone: the row follows `me.isAdmin` (FR-APP-003).
      void refreshMe();
    }
  }

  function stages(tested: MediaPathTest): { label: MessageId; outcome: Outcome; detail?: string }[] {
    const { serverEngineVersion: server, nodeEngineVersion: node } = tested;
    return [
      { label: 'speakers.mediaPath.controlChannel', outcome: OUTCOMES.controlChannel[tested.controlChannel] },
      { label: 'speakers.mediaPath.mediaPort', outcome: OUTCOMES.mediaPort[tested.mediaPort] },
      { label: 'speakers.mediaPath.mediaClient', outcome: OUTCOMES.mediaClient[tested.mediaClient] },
      {
        label: 'speakers.mediaPath.engineVersions',
        outcome: OUTCOMES.engineVersions[tested.engineVersions],
        ...(tested.engineVersions === 'mismatch' && server && node
          ? { detail: intl.formatMessage({ id: 'speakers.mediaPath.versions' }, { server, node }) }
          : {}),
      },
    ];
  }

  let words: ReactNode = null;
  let list: ReactNode = null;
  if (result) {
    const shown = stages(result);
    const problems = shown.filter(({ outcome }) => outcome.hint !== undefined).length;
    const time = formatIsoDateTime(intl, result.testedAt);
    words = intl.formatMessage(
      { id: problems === 0 ? 'speakers.mediaPath.summaryOk' : 'speakers.mediaPath.summaryProblems' },
      { time, count: problems },
    );
    list = (
      <ul className={styles.stages}>
        {shown.map(({ label, outcome, detail }) => {
          const Glyph = GLYPH[outcome.badge];
          return (
            <li key={label} className={styles.stage} data-outcome={outcome.badge}>
              <Glyph size="sm" />
              <span className={styles.stageWords}>
                <span>
                  <b>{intl.formatMessage({ id: label })}</b> {intl.formatMessage({ id: outcome.label })}
                </span>
                {detail ? <span className={styles.stageNote}>{detail}</span> : null}
                {outcome.hint ? <span className={styles.stageNote}>{intl.formatMessage({ id: outcome.hint })}</span> : null}
              </span>
            </li>
          );
        })}
      </ul>
    );
  } else if (heartbeat !== undefined) {
    words =
      heartbeat === null
        ? intl.formatMessage({ id: 'speakers.list.noHeartbeat' })
        : intl.formatMessage({ id: 'speakers.detail.heartbeatAt' }, { time: formatIsoDateTime(intl, heartbeat) });
  }

  return (
    <SettingRow
      title={intl.formatMessage({ id: 'speakers.mediaPath.title' })}
      // Always there, so the result that appears in it is announced.
      note={<span role="status">{words}</span>}
      end={
        <Button variant="secondary" isPending={isTesting} onPress={() => void test()}>
          {intl.formatMessage({ id: 'speakers.mediaPath.test' })}
        </Button>
      }
      below={error || list ? <>{error ? <ErrorAlert error={error} /> : null}{list}</> : undefined}
    />
  );
}
