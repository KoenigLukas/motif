import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Alert, SettingRow, Slider } from '../../components';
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
 * value as text (FR-AUDIO-005). The answer may come after the user has left the page: then it is told as a toast.
 * While the slider is in use it shows its own value, so a live re-read cannot move it.
 */
export function SavedVolumeRow({ speaker, onSaved, onGone, onReload }: SavedVolumeRowProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [draft, setDraft] = useState<number | null>(null);
  const [isSaving, setIsSaving] = useState(false);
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
    if (!api || isSaving) {
      return;
    }
    if (value === speaker.savedVolume) {
      setDraft(null);
      return;
    }
    setIsSaving(true);
    setProblem(null);
    const result = await callApi(() =>
      api.client.PATCH('/speakers/{speakerId}', {
        params: { path: { speakerId: speaker.id } },
        body: { savedVolume: value },
      }),
    );
    setIsSaving(false);
    // The slider goes back to what the server confirms (or the last confirmed value on failure).
    setDraft(null);
    if (result.ok) {
      onSaved(result.data);
      return;
    }
    const { error } = result;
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
              <Alert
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
                value={draft ?? speaker.savedVolume}
                onChange={setDraft}
                onChangeEnd={(value) => void save(value)}
                isDisabled={!speaker.online || isSaving}
                disabledReason={
                  speaker.online
                    ? undefined
                    : intl.formatMessage({ id: 'speakers.savedVolume.disabledReason' }, { name: speaker.name })
                }
                statusText={isSaving ? intl.formatMessage({ id: 'speakers.savedVolume.saving' }) : undefined}
              />
            ) : null}
          </>
        ) : undefined
      }
    />
  );
}
