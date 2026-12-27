import { useLatest } from '../../hooks/useTimers';
import { useId, useState } from 'react';
import { createPortal } from 'react-dom';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, type PlaybackSession, type SessionMember } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Message, VolumeSlider } from '../../components';
import { VolumeIcon } from '../../icons';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useLateNotice } from '../shared/useLateNotice';
import type { SessionSlotContext } from './PlaybackSessionSlots';
import { useVolumeDraft, type VolumeDraft } from './SessionVolumeDraft';
import { markUnconfirmed, useUnconfirmed } from './SessionVolumeWarnings';
import {
  levelLabel,
  memberDisabledReason,
  memberHasSlider,
  offlineAfterMasterText,
  offlineLevelText,
  outputLine,
  rateLimitedText,
  type SessionVolumeProblem,
  volumeNotConfirmedText,
  volumeText,
} from './volumeText';
import styles from './SessionVolume.module.css';

function memberNames(
  intl: IntlShape,
  session: PlaybackSession,
  speakerIds: readonly string[] | undefined,
): string[] {
  return (speakerIds ?? []).map(
    (id) => session.members.find((member) => member.speaker.id === id)?.speaker.name ?? intl.formatMessage({ id: 'playback.file.aSpeaker' }),
  );
}


function isRunning(session: PlaybackSession): boolean {
  return session.lifecycle === 'active' || session.lifecycle === 'starting';
}

/** What the volume of a playback needs from where it is shown: the session view or the player bar. */
export interface SessionVolumeContext extends Pick<SessionSlotContext, 'session' | 'refresh' | 'markGone' | 'isSpeakersShown'> {
  /** `isAhead`: the state is newer than its incarnation says, so a read with the same one is older. */
  readonly setSession: (session: PlaybackSession, isAhead?: boolean) => void;
}

/** One volume of a playback: its slider's draft, and what the last change had to say. */
export interface SessionVolumeControl {
  readonly draft: VolumeDraft;
  readonly problem: SessionVolumeProblem | null;
  readonly dismissProblem: () => void;
  /** Without the right to change it (E7) there is no slider. */
  readonly removed: boolean;
}

/**
 * The Master of a room or speaker-group session (change-volume CV-1 to CV-5, E1 to E7).
 * Sends `setMasterVolume` with the incarnation of the last
 * read; a `stale_incarnation` is retried once, silently, after a re-read (Q1 answered: B).
 */
export function useMasterVolume(
  context: SessionVolumeContext,
): SessionVolumeControl & { readonly offlineNames: readonly string[]; readonly dismissOffline: () => void } {
  const intl = useIntl();
  const T = volumeText(intl);
  const { api, refreshMe } = useSession();
  const latest = useLatest(context);
  const [problem, setProblem] = useState<SessionVolumeProblem | null>(null);
  const late = useLateNotice();
  const say = (next: SessionVolumeProblem) => late.report(latest.current.session, next, setProblem);
  const [offlineNames, setOfflineNames] = useState<readonly string[]>([]);
  const master = context.session.masterVolume ?? 0;

  async function reread(): Promise<PlaybackSession | null> {
    if (!api) {
      return null;
    }
    const sessionId = latest.current.session.id;
    const result = await callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } } }),
    );
    if (result.ok) {
      latest.current.setSession(result.data);
      return result.data;
    }
    if (result.error.code === 'not_found') {
      latest.current.markGone();
    }
    return null;
  }

  async function send(volume: number): Promise<void | number> {
    if (!api) {
      return;
    }
    setProblem(null);
    setOfflineNames([]);
    const sessionId = latest.current.session.id;
    const concerned = latest.current.session.members.map((member) => member.speaker.id);
    let incarnation = latest.current.session.incarnation;
    for (let attempt = 0; attempt < 2; attempt += 1) {
      const result = await callApi(() =>
        api.client.PUT('/playback/sessions/{sessionId}/master-volume', {
          params: { path: { sessionId } },
          body: { incarnation, volume },
        }),
      );
      if (result.ok) {
        latest.current.setSession(result.data);
        // CV-5: an offline member keeps the new master for when it returns.
        setOfflineNames(
          result.data.members.filter((member) => member.status === 'offline').map((member) => member.speaker.name),
        );
        return;
      }
      const { error } = result;
      if (error.code === 'stale_incarnation') {
        const fresh = await reread();
        if (fresh === null) {
          return;
        }
        const stillMembers = concerned.every((id) => fresh.members.some((member) => member.speaker.id === id));
        if (attempt === 0 && fresh.id === sessionId && isRunning(fresh) && stillMembers) {
          // E2: one silent retry with the same number and the newest incarnation known.
          incarnation = Math.max(fresh.incarnation, error.details.currentIncarnation ?? 0);
          continue;
        }
        if (isRunning(fresh)) {
          say({ variant: 'warning', title: T.STALE_TEXT });
        }
        return;
      }
      return fail(error);
    }
  }

  async function fail(error: NormalizedApiError): Promise<void | number> {
    switch (error.code) {
      case 'rate_limited': {
        // E11: hold further sends until the wait ends.
        const seconds = error.details.retryAfterSeconds ?? 1;
        say({ variant: 'warning', title: rateLimitedText(intl, seconds) });
        return seconds;
      }
      case 'not_found':
        latest.current.markGone();
        return;
      case 'session_not_active':
        say({ variant: 'danger', title: T.ENDED_TEXT });
        latest.current.refresh();
        return;
      case 'forbidden':
        // E7: the control goes, the numbers stay as text; the re-read brings it back once the right is there again.
        latest.current.setSession({ ...latest.current.session, canControl: false });
        say({ variant: 'danger', title: T.FORBIDDEN_TEXT });
        void refreshMe();
        latest.current.refresh();
        return;
      case 'validation_failed': {
        const noMaster = error.details.fields?.some((field) => field.problem === 'no_master_volume') ?? false;
        say({ variant: 'danger', title: noMaster ? T.NO_MASTER_TEXT : T.VOLUME_RANGE_TEXT });
        return;
      }
      case 'node_refused':
      case 'node_timeout': {
        // E5: never shown as applied; the returned numbers come from a re-read.
        const before = latest.current.session;
        say({ variant: 'danger', title: volumeNotConfirmedText(intl, memberNames(intl, before, error.details.speakerIds)) });
        const fresh = await reread();
        if (fresh !== null) {
          markUnconfirmed(fresh.id, fresh.incarnation, error.details.speakerIds ?? []);
        }
        return;
      }
      default:
        say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
    }
  }

  const draft = useVolumeDraft(master, send);
  return {
    draft,
    problem,
    dismissProblem: () => setProblem(null),
    removed: !context.session.canControl,
    offlineNames,
    dismissOffline: () => setOfflineNames([]),
  };
}

/** The session view's `masterVolume` slot (change-volume CV-1 to CV-5, PB-13). */
export function SessionMasterVolume({ context }: { readonly context: SessionSlotContext }) {
  const intl = useIntl();
  const T = volumeText(intl);
  const { draft, problem, dismissProblem, removed, offlineNames } = useMasterVolume(context);

  return (
    <div className={styles.master}>
      {problem ? (
        <Message variant={problem.variant} title={problem.title} onDismiss={dismissProblem} />
      ) : null}
      {removed ? (
        <p className={styles.text}>
          {T.MASTER_LABEL}: {context.session.masterVolume ?? 0}
        </p>
      ) : (
        <div {...draft.inputProps} className={styles.masterSlider}>
          <VolumeSlider
            label={T.MASTER_LABEL}
            icon={<VolumeIcon aria-hidden="true" />}
            value={draft.value}
            onChange={draft.onChange}
            onChangeEnd={draft.onChangeEnd}
          />
        </div>
      )}
      {offlineNames.map((name) => (
        <p key={name} className={styles.note}>
          {offlineAfterMasterText(intl, name)}
        </p>
      ))}
    </div>
  );
}

/**
 * The level of one member in this playback (change-volume CV-1 to CV-3, E1 to E7). Sends
 * `setSpeakerSessionVolume` with the volume only (it has no incarnation to go stale). Without a
 * member there is nothing to change (`removed`).
 */
export function useMemberVolume(
  member: SessionMember | undefined,
  context: SessionVolumeContext,
): SessionVolumeControl & {
  readonly disabledReason: string | null;
  /** The problem came while the sheet of the speakers was closed: it stands on the page then. */
  readonly isOnPage: boolean;
} {
  const intl = useIntl();
  const T = volumeText(intl);
  const { api, refreshMe } = useSession();
  const latest = useLatest(context);
  const [problem, setProblem] = useState<SessionVolumeProblem | null>(null);
  const late = useLateNotice();
  const [isOnPage, setIsOnPage] = useState(false);
  const say = (next: SessionVolumeProblem) =>
    late.report(latest.current.session, next, (shown) => {
      setProblem(shown);
      setIsOnPage(latest.current.isSpeakersShown === false);
    });
  /** E4: the server said offline at this read; the slider stays disabled until the next read. */
  const [offlineAt, setOfflineAt] = useState<number | null>(null);
  const { session } = context;
  const speakerId = member?.speaker.id ?? '';
  const name = member?.speaker.name ?? '';

  async function send(volume: number): Promise<void | number> {
    if (!api) {
      return;
    }
    setProblem(null);
    const result = await callApi(() =>
      api.client.PUT('/speakers/{speakerId}/session-volume', {
        params: { path: { speakerId } },
        body: { volume },
      }),
    );
    if (result.ok) {
      const returned = result.data.playback.sessionVolume;
      const current = latest.current.session;
      if (returned) {
        // The server's levels for this member; the re-read brings the rest (CV-3), the new incarnation too.
        const changed: PlaybackSession = {
          ...current,
          members: current.members.map((each) =>
            each.speaker.id === speakerId
              ? { ...each, individualVolume: returned.individualVolume, outputVolume: returned.outputVolume }
              : each,
          ),
        };
        latest.current.setSession(changed, true);
      }
      latest.current.refresh();
      return;
    }
    const { error } = result;
    switch (error.code) {
      case 'rate_limited': {
        const seconds = error.details.retryAfterSeconds ?? 1;
        say({ variant: 'warning', title: rateLimitedText(intl, seconds) });
        return seconds;
      }
      case 'not_found':
        latest.current.markGone();
        return;
      case 'session_not_active':
        say({ variant: 'danger', title: T.ENDED_TEXT });
        latest.current.refresh();
        return;
      case 'speaker_offline':
        setOfflineAt(latest.current.session.incarnation);
        say({ variant: 'warning', title: offlineLevelText(intl, name) });
        latest.current.refresh();
        return;
      case 'forbidden':
        latest.current.setSession({
          ...latest.current.session,
          members: latest.current.session.members.map((each) =>
            each.speaker.id === speakerId ? { ...each, canSetVolume: false } : each,
          ),
        });
        say({ variant: 'danger', title: T.FORBIDDEN_TEXT });
        void refreshMe();
        latest.current.refresh();
        return;
      case 'validation_failed':
        say({ variant: 'danger', title: T.VOLUME_RANGE_TEXT });
        return;
      case 'node_refused':
      case 'node_timeout': {
        say({ variant: 'danger', title: volumeNotConfirmedText(intl, [name]) });
        const sessionId = latest.current.session.id;
        const reread = await callApi(() =>
          api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } } }),
        );
        if (reread.ok) {
          latest.current.setSession(reread.data);
          markUnconfirmed(sessionId, reread.data.incarnation, [speakerId]);
        } else if (reread.error.code === 'not_found') {
          latest.current.markGone();
        }
        return;
      }
      default:
        say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
    }
  }

  const statusReason = member ? memberDisabledReason(intl, member.status, name) : null;
  const offlineReason = offlineAt === session.incarnation ? offlineLevelText(intl, name) : null;
  const disabledReason = statusReason ?? offlineReason;
  const draft = useVolumeDraft(member?.individualVolume ?? 0, send, disabledReason !== null);
  return {
    draft,
    problem,
    dismissProblem: () => setProblem(null),
    removed: !member?.canSetVolume || !memberHasSlider(member.status),
    disabledReason,
    isOnPage,
  };
}

/** The session view's `memberVolume` slot (PB-10): "This speaker's level" and the volume line "Volume N", as returned. */
export function SessionMemberVolume({
  member,
  context,
  isMain = false,
}: {
  readonly member: SessionMember;
  readonly context: SessionSlotContext;
  /** The volume of the whole playback: its only speaker, without a master. */
  readonly isMain?: boolean;
}) {
  const intl = useIntl();
  const { session } = context;
  const { draft, problem, dismissProblem, removed, disabledReason, isOnPage } = useMemberVolume(member, context);
  const unconfirmed = useUnconfirmed(session.id, session.incarnation, member.speaker.id);
  // PB-10: the output is a note only when it differs from the slider's number or is unconfirmed; the
  // plain "Volume N" would repeat the percentage the slider shows.
  const master = session.masterVolume;
  const differs = (master !== null && master !== undefined && master < 100) || member.outputVolume !== member.individualVolume;
  const output = unconfirmed || differs ? outputLine(intl, member.outputVolume, { unconfirmed, master }) : null;
  const noteId = useId();
  const notice = problem ? <Message variant={problem.variant} title={problem.title} onDismiss={dismissProblem} /> : null;
  // The volume of the whole playback always stands on the page.
  const pageHost = !isMain && isOnPage && context.isSpeakersShown === false ? context.noticeHost : null;

  return (
    <div className={styles.level}>
      {pageHost ? createPortal(notice, pageHost) : notice}
      {removed ? null : (
        <div {...draft.inputProps} className={isMain ? styles.masterSlider : undefined}>
          <VolumeSlider
            label={levelLabel(intl, member.speaker.name)}
            icon={isMain ? <VolumeIcon aria-hidden="true" /> : undefined}
            value={disabledReason ? member.individualVolume : draft.value}
            onChange={draft.onChange}
            onChangeEnd={draft.onChangeEnd}
            isDisabled={disabledReason !== null}
            disabledReason={disabledReason ?? undefined}
            descriptionId={output ? noteId : undefined}
            className={styles.memberSlider}
          />
        </div>
      )}
      {output ? (
        <p id={noteId} className={styles.outputNote}>
          {output}
        </p>
      ) : null}
    </div>
  );
}
