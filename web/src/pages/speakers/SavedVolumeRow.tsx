import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Speaker } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { useSession } from '../../session/SessionContext';
import { Message, SettingRow, Slider } from '../../components';
import { errorTextFor } from '../shared/errorText';
import { useLateNotice } from '../shared/useLateNotice';
import { lateTitle } from './lateTitle';

export interface SavedVolumeRowProps {
  readonly speaker: Speaker;
  /** The server-confirmed speaker from the update answer. */
  readonly onSaved: (speaker: Speaker) => void;
  readonly onGone: () => void;
  /** Re-read the speaker (after a refusal that shows the state changed). */
  readonly onReload: () => void;
}

interface VolumeProblem {
  readonly title: string;
  readonly body?: string;
}

/**
 * "Volume at the start" (CD3 SK-13): the speaker's saved default for future sessions, not the level of the
 * running playback (that is in the hero). Manage gets a slider that saves when released; Use alone gets the
 * value as text (FR-AUDIO-005). The released value shows at once and is saved without a word (ADR 0145, D-262):
 * one request runs at a time, the last value wins, and only a failure is told, in place or, once the user has left
 * the page, as a toast. A live re-read moves neither a slider in use nor a value on its way.
 */
export function SavedVolumeRow({ speaker, onSaved, onGone, onReload }: SavedVolumeRowProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  /** The value under the finger or the key. */
  const [draft, setDraft] = useState<number | null>(null);
  /** The released value until the server has answered. */
  const [wanted, setWanted] = useState<number | null>(null);
  /** The same for the running save, which sends it when it differs from what it sent; null while none runs. */
  const wantedNow = useRef<number | null>(null);
  const [problem, setProblem] = useState<VolumeProblem | null>(null);
  const late = useLateNotice();

  const inSession = speaker.playback.state !== 'idle';
  // The title says what it is; only a running playback needs a word more.
  const help = inSession ? intl.formatMessage({ id: 'speakers.savedVolume.helpInSession' }) : undefined;

  /** In place while the row is on the page; once it is gone, as a toast that names the speaker. */
  function fail(shown: VolumeProblem) {
    if (late.isHere()) {
      setProblem(shown);
      return;
    }
    late.tell({
      variant: 'danger',
      title: lateTitle(intl, speaker.name, shown.title),
      ...(shown.body ? { body: shown.body } : {}),
    });
  }

  async function save(value: number) {
    setDraft(null);
    const isRunning = wantedNow.current !== null;
    if (!api || (!isRunning && value === speaker.savedVolume)) {
      return;
    }
    setProblem(null);
    setWanted(value);
    wantedNow.current = value;
    if (isRunning) {
      return;
    }
    let failure: NormalizedApiError | null = null;
    for (let sent: number | null = null; wantedNow.current !== sent && late.isSameUser(); ) {
      sent = wantedNow.current;
      const result = await callApi(() =>
        api.client.PATCH('/speakers/{speakerId}', {
          params: { path: { speakerId: speaker.id } },
          body: { savedVolume: sent! },
        }),
      );
      // A value released meanwhile does not depend on this one: it is sent also after a refusal.
      failure = result.ok ? null : result.error;
      if (result.ok) {
        onSaved(result.data);
      } else if (result.error.code === 'not_found') {
        break;
      }
    }
    wantedNow.current = null;
    // The slider shows what the server confirmed last.
    setWanted(null);
    if (failure) {
      tellFailure(failure);
    }
  }

  function tellFailure(error: NormalizedApiError) {
    if (error.code === 'not_found') {
      onGone();
      return;
    }
    if (error.code === 'validation_failed') {
      fail({ title: intl.formatMessage({ id: 'speakers.savedVolume.invalid' }) });
      return;
    }
    if (error.code === 'speaker_offline') {
      fail({
        title: intl.formatMessage({ id: 'speakers.savedVolume.offlineTitle' }, { name: speaker.name }),
        body: intl.formatMessage({ id: 'speakers.savedVolume.offlineBody' }),
      });
      onReload();
      return;
    }
    if (error.code === 'forbidden') {
      void refreshMe();
      onReload();
    }
    fail({ title: errorTextFor(intl, error) });
  }

  const title = intl.formatMessage({ id: 'speakers.savedVolume.title' });
  return (
    <SettingRow
      title={title}
      note={help}
      end={speaker.rights.manage ? undefined : intl.formatNumber(speaker.savedVolume)}
      below={
        speaker.rights.manage || problem ? (
          <>
            {problem ? (
              <Message
                variant="danger"
                title={problem.title}
                body={problem.body}
                onDismiss={() => setProblem(null)}
              />
            ) : null}
            {speaker.rights.manage ? (
              <Slider
                label={title}
                isLabelHidden
                value={draft ?? wanted ?? speaker.savedVolume}
                onChange={setDraft}
                onChangeEnd={(value) => void save(value)}
                isDisabled={!speaker.online}
                disabledReason={
                  speaker.online
                    ? undefined
                    : intl.formatMessage({ id: 'speakers.savedVolume.disabledReason' }, { name: speaker.name })
                }
              />
            ) : null}
          </>
        ) : undefined
      }
    />
  );
}
