import { useId, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Link, Message, VolumeSlider } from '../../components';
import { apiErrorTexts } from '../../errors';
import { useVolumeDraft } from './SessionVolumeDraft';
import {
  appliesOnlyText,
  levelLabel,
  offlineLevelText,
  outputLine,
  rateLimitedText,
  type SessionVolumeProblem,
  volumeNotConfirmedText,
  volumeText,
} from './volumeText';
import styles from './SessionVolume.module.css';

export interface SpeakerSessionVolumeProps {
  readonly speaker: Speaker;
  /** Re-reads the speaker (after an answer or a refusal; a 404 then shows the page's not-found state). */
  readonly onRefresh: () => void;
  /** Optional: shows the server-confirmed speaker of a `200` at once, before the re-read. */
  readonly onSaved?: (speaker: Speaker) => void;
}

/**
 * The session-volume slot of `/speakers/:speakerId` (playback-sessions PB-20, change-volume CV-9):
 * "Volume in this playback" while `playback.sessionVolume` is present and the user has Use. No Master
 * and no Stop here; a busy speaker shows no session details and no link (FR-PLAY-007).
 */
export function SpeakerSessionVolume({ speaker, onRefresh, onSaved }: SpeakerSessionVolumeProps) {
  const intl = useIntl();
  const T = volumeText(intl);
  const { api, refreshMe } = useSession();
  const headingId = useId();
  const [problem, setProblem] = useState<SessionVolumeProblem | null>(null);
  // E7: the slider goes until the next read says what this user may do.
  const [refusedFor, setRefusedFor] = useState<Speaker | null>(null);
  const sessionVolume = speaker.playback.sessionVolume;
  const individual = sessionVolume?.individualVolume ?? 0;

  async function send(volume: number): Promise<void | number> {
    if (!api) {
      return;
    }
    setProblem(null);
    const result = await callApi(() =>
      api.client.PUT('/speakers/{speakerId}/session-volume', {
        params: { path: { speakerId: speaker.id } },
        body: { volume },
      }),
    );
    if (result.ok) {
      if (onSaved) {
        onSaved(result.data);
      } else {
        onRefresh();
      }
      return;
    }
    const { error } = result;
    switch (error.code) {
      case 'rate_limited': {
        const seconds = error.details.retryAfterSeconds ?? 1;
        setProblem({ variant: 'warning', title: rateLimitedText(intl, seconds) });
        return seconds;
      }
      case 'not_found':
        // E6: the speaker is gone or Use was lost; the re-read shows the page's own state.
        onRefresh();
        return;
      case 'session_not_active':
        setProblem({ variant: 'danger', title: T.ENDED_TEXT });
        onRefresh();
        return;
      case 'speaker_offline':
        setProblem({ variant: 'warning', title: offlineLevelText(intl, speaker.name) });
        onRefresh();
        return;
      case 'forbidden':
        setRefusedFor(speaker);
        setProblem({ variant: 'danger', title: T.FORBIDDEN_TEXT });
        void refreshMe();
        onRefresh();
        return;
      case 'validation_failed':
        setProblem({ variant: 'danger', title: T.VOLUME_RANGE_TEXT });
        return;
      case 'node_refused':
      case 'node_timeout':
        setProblem({ variant: 'danger', title: volumeNotConfirmedText(intl, [speaker.name]) });
        onRefresh();
        return;
      default:
        setProblem({
          variant: 'danger',
          title: apiErrorTexts(intl, error).message,
        });
    }
  }

  const offlineReason = speaker.online ? null : offlineLevelText(intl, speaker.name);
  const draft = useVolumeDraft(individual, send, offlineReason !== null);

  if (!sessionVolume || !speaker.rights.use) {
    return null;
  }

  const { state, sessionId } = speaker.playback;
  const showLink = (state === 'starting' || state === 'playing') && Boolean(sessionId);

  return (
    <section className={styles.card} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.cardTitle}>
        {T.SPEAKER_SECTION_HEADING}
      </h2>
      {state === 'busy' ? <p className={styles.note}>{T.IN_USE_ELSEWHERE_TEXT}</p> : null}
      {problem ? (
        <Message variant={problem.variant} title={problem.title} onDismiss={() => setProblem(null)} />
      ) : null}
      {refusedFor === speaker ? null : (
        <div {...draft.inputProps}>
          <VolumeSlider
            label={levelLabel(intl, speaker.name)}
            value={offlineReason ? individual : draft.value}
            onChange={draft.onChange}
            onChangeEnd={draft.onChangeEnd}
            isDisabled={offlineReason !== null}
            disabledReason={offlineReason ?? undefined}
          />
        </div>
      )}
      <p className={styles.text}>{outputLine(intl, sessionVolume.outputVolume)}</p>
      <p className={styles.muted}>{appliesOnlyText(intl, speaker.savedVolume)}</p>
      {showLink ? (
        <p className={styles.text}>
          <Link className={styles.link} href={`/playback/${sessionId}`}>
            {intl.formatMessage({ id: 'playback.control.open' })}
          </Link>
        </p>
      ) : null}
    </section>
  );
}
