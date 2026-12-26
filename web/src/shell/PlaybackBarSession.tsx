import { useId, useLayoutEffect, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useIntl } from 'react-intl';
import { shownTitle, type PlaybackSession } from '../api';
import { IconButton, Link, PlaybackProgress, usePlaybackPosition } from '../components';
import { PauseIcon, PlayIcon, SkipBackIcon, SkipForwardIcon } from '../icons';
import { OriginSymbol } from '../pages/playback/OriginSymbol';
import {
  StopButton,
  StopOutcomeAlert,
  removesStop,
  stopOutcomeText,
  useSessionStop,
  type StopOutcome,
} from '../pages/playback/PlaybackBarStop';
import { playbackAbilities, type PlaybackAbilities } from '../pages/playback/player/PlaybackBarAbilities';
import { FileControlAlert, isLastFile, hasTooFewToShuffle, useFileControl, type FileControl, type FileControlError } from '../pages/playback/player/PlaybackBarFile';
import { PlaybackCover, PlaybackLevelMark, playbackWords } from '../pages/playback/player/PlaybackBarSong';
import { PlaybackBarNotice, type PlaybackBarNoticeProps } from '../pages/playback/player/PlaybackBarNotice';
import { PlaybackBarVolume, PlaybackBarVolumeAlert, usePlaybackVolume } from '../pages/playback/player/PlaybackBarVolume';
import { RepeatKey, ShuffleKey } from '../pages/playback/player/PlayerKeys';
import { skipName } from '../pages/playback/player/skipName';
import styles from '../pages/playback/player/PlayerBar.module.css';

/** Cover, place, song and artist: one link to the playback's page. */
function Song({ session, name }: { readonly session: PlaybackSession; readonly name: string }) {
  const intl = useIntl();
  const words = playbackWords(intl, session);
  return (
    <Link variant="inline" href={`/playback/${session.id}`} className={styles.song}>
      <PlaybackCover session={session} className={styles.songCover} />
      <span className={styles.songText} title={[name, words.title, words.line].filter(Boolean).join(' · ')}>
        <span className={styles.place}>
          <OriginSymbol origin={session.origin} name={name} />
          <b>{name}</b>
          <PlaybackLevelMark session={session} />
        </span>
        <span className={styles.title}>{words.title}</span>
        {words.line ? (
          <span className={styles.line} data-state={words.lineIsState || undefined}>
            {words.line}
          </span>
        ) : null}
        {words.showsState ? null : <span className={styles.hidden}>{words.state}</span>}
      </span>
    </Link>
  );
}

function Transport({
  session,
  name,
  can,
  control,
}: {
  readonly session: PlaybackSession;
  readonly name: string;
  readonly can: PlaybackAbilities;
  readonly control: FileControl;
}) {
  const intl = useIntl();
  const lastNoteId = useId();
  const { pending } = control;
  const last = isLastFile(session);
  const origin = { hasOrigin: 'true', origin: name };
  const nextState = pending === 'next' ? 'nexting' : 'next';
  const isBusy = control.waitSeconds > 0 || pending !== null;
  // One request at a time: a blocked button stays focusable and does nothing.
  const press = (own: boolean, action: () => void, blocked = false) => {
    const inert = blocked || control.waitSeconds > 0 || (pending !== null && !own);
    return { 'aria-disabled': inert || undefined, isPending: own, onPress: inert ? () => undefined : action };
  };
  return (
    <div className={styles.controls} data-transport="">
      {can.shuffle ? (
        <ShuffleKey
          className={styles.mode}
          isOn={control.isShuffled}
          hasTooFew={!control.isShuffled && hasTooFewToShuffle(session)}
          targetName={name}
          isInert={isBusy}
          onPress={control.pressShuffle}
        />
      ) : null}
      {can.previous ? (
        <IconButton
          variant="quiet"
          className={styles.skip}
          aria-label={skipName(intl, can, 'previous', pending === 'previous', name)}
          tooltip={intl.formatMessage({ id: 'components.transport.previous' })}
          {...press(pending === 'previous', control.pressPrevious)}
        >
          <SkipBackIcon />
        </IconButton>
      ) : null}
      {can.toggle ? (
        <IconButton
          variant={can.toggle === 'pause' ? 'primary' : 'secondary'}
          className={styles.play}
          data-sounds={can.toggle === 'pause' || undefined}
          aria-label={intl.formatMessage({ id: `shell.fileControl.name.${can.toggle}` }, origin)}
          tooltip={intl.formatMessage({ id: `shell.fileControl.label.${can.toggle}` })}
          {...press(false, control.press)}
        >
          {can.toggle === 'pause' ? <PauseIcon /> : <PlayIcon />}
        </IconButton>
      ) : null}
      {can.next ? (
        <IconButton
          variant="quiet"
          className={styles.skip}
          aria-label={skipName(intl, can, 'next', pending === 'next', name)}
          tooltip={intl.formatMessage({ id: last ? 'shell.playbackBar.lastFile' : `shell.fileControl.label.${nextState}` })}
          aria-describedby={last ? lastNoteId : undefined}
          {...press(pending === 'next', control.pressNext, last)}
        >
          <SkipForwardIcon />
        </IconButton>
      ) : null}
      {can.repeat && session.file ? (
        <RepeatKey className={styles.mode} mode={session.file.repeatMode} targetName={name} isInert={isBusy} onRepeat={control.setRepeat} />
      ) : null}
      {can.next && last ? (
        <span id={lastNoteId} className={styles.hidden}>
          {intl.formatMessage({ id: 'shell.playbackBar.lastFile' })}
        </span>
      ) : null}
    </div>
  );
}

/** Elapsed time, the seek line (D-231) and the total time. */
function Progress({
  session,
  onSeek,
}: {
  readonly session: PlaybackSession;
  readonly onSeek: ((positionMs: number) => Promise<void>) | undefined;
}) {
  const { file } = session;
  const trackKey = `${session.incarnation}/${file?.currentPosition ?? ''}`;
  const shown = usePlaybackPosition({
    positionMs: file?.mediaPositionMs ?? 0,
    durationMs: file?.mediaDurationMs,
    playing: session.sourceStatus === 'connected',
    key: trackKey,
  });
  return file ? (
    <PlaybackProgress
      className={styles.progress}
      positionMs={shown}
      durationMs={file.mediaDurationMs}
      fileName={shownTitle(file.currentTitle, file.currentFileName)}
      trackKey={trackKey}
      onSeek={onSeek}
      seekKey={`${file.currentPosition}/${file.currentFileName}`}
    />
  ) : null;
}

/**
 * The bar of the chosen playback: its song, the controls it offers (`playbackAbilities`) and its
 * alerts. The others mount here too, so a request in flight, a volume step not yet sent and the
 * outcome stay with their playback while the choice moves: they draw only a notice per outcome.
 */
export function PlaybackBarSession({
  session,
  name,
  isShown,
  cue,
  noticesPlace,
  onAlertCount,
}: {
  readonly session: PlaybackSession;
  readonly name: string;
  readonly isShown: boolean;
  readonly cue: ReactNode;
  /** Where the bar collects the notices of all playbacks. */
  readonly noticesPlace: HTMLElement | null;
  /** Tells the bar how many alerts and notices this playback shows. */
  readonly onAlertCount: (sessionId: string, count: number) => void;
}) {
  const intl = useIntl();
  const stop = useSessionStop(session, name);
  const control = useFileControl(session);
  const volume = usePlaybackVolume(session);
  // Only the notice is put away: choosing the playback still shows the whole alert.
  const [dismissed, setDismissed] = useState<{ stop?: StopOutcome | null; file?: FileControlError | null }>({});

  const notices: (Omit<PlaybackBarNoticeProps, 'name'> & { readonly key: string })[] = [];
  const { outcome } = stop;
  const { problem } = volume.control;
  if (!isShown && outcome !== null && dismissed.stop !== outcome) {
    notices.push({
      key: 'stop',
      variant: outcome.kind === 'ended' ? 'info' : 'danger',
      text: stopOutcomeText(intl, outcome),
      action: removesStop(outcome)
        ? undefined
        : {
            label: intl.formatMessage({ id: outcome.kind === 'refused' ? 'shell.stop.tryAgain' : 'shell.stop.label.again' }),
            onPress: stop.stop,
          },
      onDismiss: () => setDismissed((current) => ({ ...current, stop: outcome })),
    });
  }
  if (!isShown && control.error !== null && dismissed.file !== control.error) {
    const { error } = control;
    notices.push({
      key: 'file',
      variant: error.kind === 'unconfirmed' ? 'warning' : 'danger',
      text: error.text,
      onDismiss: () => setDismissed((current) => ({ ...current, file: error })),
    });
  }
  if (!isShown && problem !== null) {
    notices.push({ key: 'volume', variant: problem.variant, text: problem.title, onDismiss: volume.control.dismissProblem });
  }
  if (volume.offlineText !== null) {
    notices.push({ key: 'offline', variant: 'info', text: volume.offlineText, onDismiss: volume.dismissOffline });
  }
  const alerts = isShown ? [outcome, control.error, problem].filter((each) => each !== null).length : 0;
  const count = notices.length + alerts;
  useLayoutEffect(() => {
    onAlertCount(session.id, count);
    return () => onAlertCount(session.id, 0);
  }, [onAlertCount, session.id, count]);

  const drawnNotices =
    noticesPlace === null
      ? null
      : createPortal(
          notices.map(({ key, ...notice }) => <PlaybackBarNotice key={key} name={name} {...notice} />),
          noticesPlace,
        );
  if (!isShown) {
    return drawnNotices;
  }
  const refused = outcome?.kind === 'refused';
  const offered = playbackAbilities(session);
  // After a refusal for good (E3 to E6) the transport goes; Stop and the volume stay.
  const can =
    refused || control.error?.kind === 'removed'
      ? { ...offered, toggle: null, next: false, previous: false, seek: false, shuffle: false, repeat: false, position: false }
      : offered;
  const hasTransport = can.toggle !== null || can.next || can.previous;
  // D-231: the line seeks while no other control runs.
  const maySeek = can.seek && control.waitSeconds === 0 && (control.pending === null || control.pending === 'seek');
  return (
    <>
      <div
        role="group"
        className={styles.session}
        aria-label={intl.formatMessage({ id: 'shell.playbackBar.session' }, { name })}
        data-has-transport={hasTransport || undefined}
        data-has-progress={can.position || undefined}
      >
        <Song session={session} name={name} />
        {hasTransport ? <Transport session={session} name={name} can={can} control={control} /> : null}
        {can.position ? <Progress session={session} onSeek={maySeek ? control.seek : undefined} /> : null}
        {can.volume && !refused ? <PlaybackBarVolume volume={volume} name={name} /> : null}
        {can.stop && !refused ? (
          <StopButton session={session} state={stop} originLabel={name} hasWord className={styles.stop} />
        ) : null}
        <FileControlAlert session={session} control={control} className={styles.alert} />
        <StopOutcomeAlert session={session} state={stop} className={styles.alert} />
        <PlaybackBarVolumeAlert volume={volume} className={styles.alert} />
        {cue}
      </div>
      {drawnNotices}
    </>
  );
}
