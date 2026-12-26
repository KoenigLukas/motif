import { useEffect, useId, useState } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { useSession } from '../../../session/SessionContext';
import { Alert, VolumeSlider } from '../../../components';
import { VolumeIcon } from '../../../icons';
import {
  useMasterVolume,
  useMemberVolume,
  type SessionVolumeContext,
  type SessionVolumeControl,
} from '../SessionVolume';
import { useUnconfirmed } from '../SessionVolumeWarnings';
import { offlineAfterMasterText, outputLine } from '../volumeText';
import noticeStyles from './PlaybackBarNotice.module.css';
import styles from './PlayerBar.module.css';

export interface PlaybackVolume {
  readonly control: SessionVolumeControl;
  /** Why the level cannot be changed now (CV-1), else null. */
  readonly disabledReason: string | null;
  /** "Volume 40, not confirmed" until the next read confirms it (change-volume E5), else null. */
  readonly unconfirmedText: string | null;
  /** Speakers that take the new Master when they return (CV-5), else null. */
  readonly offlineText: string | null;
  readonly dismissOffline: () => void;
}

/**
 * The volume of a playback in the bar: the Master of its room or group, the level of a single
 * speaker. It lives as long as the playback is listed, so a step or an answer outlives the choice.
 */
export function usePlaybackVolume(session: PlaybackSession): PlaybackVolume {
  const intl = useIntl();
  const { shellReads } = useSession();
  // The server's answer shows at once, until the shell's next read brings the session again.
  const [answer, setAnswer] = useState<{ readonly to: PlaybackSession; readonly session: PlaybackSession } | null>(null);
  const shown = answer?.to === session ? answer.session : session;
  const refresh = () => void shellReads.sessions();
  const context: SessionVolumeContext = {
    session: shown,
    setSession: (next) => {
      setAnswer({ to: session, session: next });
      refresh();
    },
    refresh,
    markGone: refresh,
  };
  const [member] = shown.members;
  const master = useMasterVolume(context);
  const level = useMemberVolume(member, context);
  const unconfirmed = useUnconfirmed(shown.id, shown.incarnation);
  const isMaster = shown.masterVolume != null;
  const output = shown.masterVolume ?? member?.outputVolume ?? 0;
  const offline = master.offlineNames.filter((name) =>
    shown.members.some((each) => each.speaker.name === name && each.status === 'offline'),
  );
  return {
    control: isMaster ? master : level,
    disabledReason: isMaster ? null : level.disabledReason,
    unconfirmedText: unconfirmed ? outputLine(intl, output, { unconfirmed }) : null,
    offlineText: offline.map((name) => offlineAfterMasterText(intl, name)).join(' ') || null,
    dismissOffline: master.dismissOffline,
  };
}

export function PlaybackBarVolume({ volume, name }: { readonly volume: PlaybackVolume; readonly name: string }) {
  const intl = useIntl();
  const noteId = useId();
  const { control, disabledReason, unconfirmedText } = volume;
  const { draft } = control;
  const { abandon } = draft;
  // The draft outlives this slider: a drag that ends with it is never sent.
  useEffect(() => abandon, [abandon]);
  if (control.removed) {
    return null;
  }
  return (
    <div {...draft.inputProps} className={styles.volume}>
      <VolumeSlider
        label={intl.formatMessage({ id: 'shell.playbackBar.volume' }, { name })}
        icon={<VolumeIcon aria-hidden="true" />}
        value={draft.value}
        onChange={draft.onChange}
        onChangeEnd={draft.onChangeEnd}
        isDisabled={disabledReason !== null}
        disabledReason={disabledReason ?? undefined}
        isSaving={draft.isSaving}
        savingText={draft.savingText}
        descriptionId={unconfirmedText ? noteId : undefined}
      />
      {unconfirmedText ? (
        <p id={noteId} className={noticeStyles.volumeNote}>
          {unconfirmedText}
        </p>
      ) : null}
    </div>
  );
}

/** What the last volume change of the shown playback had to say. */
export function PlaybackBarVolumeAlert({ volume, className }: { readonly volume: PlaybackVolume; readonly className?: string }) {
  const { problem, dismissProblem } = volume.control;
  return problem ? (
    <div className={className}>
      <Alert variant={problem.variant} title={problem.title} onDismiss={dismissProblem} />
    </div>
  ) : null;
}
