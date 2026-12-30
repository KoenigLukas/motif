import { useId, useLayoutEffect, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useIntl } from 'react-intl';
import { receivedAtOf, shownTitle, type PlaybackSession } from '../api';
import { IconButton, Link, PlaybackProgress, SpotifyMark, usePlaybackPosition } from '../components';
import { PauseIcon, PlayIcon, SkipBackIcon, SkipForwardIcon } from '../icons';
import { OriginSymbol } from '../pages/playback/OriginSymbol';
import {
  StopButton,
  StopOutcomeAlert,
  useSessionStop,
  type StopOutcome,
} from '../pages/playback/PlaybackBarStop';
import { playbackAbilities, type PlaybackAbilities } from '../pages/playback/player/PlaybackBarAbilities';
import { FileControlAlert, isLastFile, hasTooFewToShuffle, useFileControl, type FileControl, type FileControlError } from '../pages/playback/player/PlaybackBarFile';
import { PlaybackCover, playbackWords } from '../pages/playback/player/PlaybackBarSong';
import { PlaybackBarNotice } from '../pages/playback/player/PlaybackBarNotice';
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
  children,
}: {
  readonly session: PlaybackSession;
  readonly name: string;
  readonly can: PlaybackAbilities;
  readonly control: FileControl;
  /** Stop, at the end of the row. */
  readonly children?: ReactNode;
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
      {children}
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
    receivedAt: receivedAtOf(session),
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
  /** Where the bar collects the notes of all playbacks. */
  readonly noticesPlace: HTMLElement | null;
  /** Tells the bar how many notes this playback shows in it. */
  readonly onAlertCount: (sessionId: string, count: number) => void;
}) {
  const intl = useIntl();
  const stop = useSessionStop(session, name);
  const control = useFileControl(session);
  const volume = usePlaybackVolume(session);
  // The answer stays with its playback; only its message is put away.
  const [dismissed, setDismissed] = useState<{ stop?: StopOutcome | null; file?: FileControlError | null }>({});
  const { outcome } = stop;
  const { offlineText } = volume;
  const count = offlineText === null ? 0 : 1;
  useLayoutEffect(() => {
    onAlertCount(session.id, count);
    return () => onAlertCount(session.id, 0);
  }, [onAlertCount, session.id, count]);

  // Told in the row of messages, of every playback; one that is not shown is named (D-277).
  const place = isShown ? undefined : name;
  const messages = (
    <>
      {dismissed.stop !== outcome ? (
        <StopOutcomeAlert state={stop} place={place} onDismiss={() => setDismissed((now) => ({ ...now, stop: outcome }))} />
      ) : null}
      {dismissed.file !== control.error ? (
        <FileControlAlert
          session={session}
          control={control}
          place={place}
          onDismiss={() => setDismissed((now) => ({ ...now, file: control.error }))}
        />
      ) : null}
      <PlaybackBarVolumeAlert volume={volume} place={place} />
      {noticesPlace !== null && offlineText !== null
        ? createPortal(<PlaybackBarNotice name={name} text={offlineText} onDismiss={volume.dismissOffline} />, noticesPlace)
        : null}
    </>
  );
  if (!isShown) {
    return messages;
  }
  const refused = outcome?.kind === 'refused';
  const offered = playbackAbilities(session);
  // After a refusal for good (E3 to E6) the transport goes; Stop and the volume stay.
  const can =
    refused || control.error?.kind === 'removed'
      ? { ...offered, toggle: null, next: false, previous: false, seek: false, shuffle: false, repeat: false, position: false }
      : offered;
  const hasStop = can.stop && !refused;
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
        {session.source.kind === 'spotify' ? (
          <div className={styles.songBox}>
            <Song session={session} name={name} />
            <SpotifyMark session={session} />
          </div>
        ) : (
          <Song session={session} name={name} />
        )}
        {hasTransport || hasStop ? (
          <Transport session={session} name={name} can={can} control={control}>
            {/* Behind the other keys, never beside the volume (D-266). */}
            {hasStop ? <StopButton session={session} state={stop} originLabel={name} className={styles.stop} /> : null}
          </Transport>
        ) : null}
        {can.position ? <Progress session={session} onSeek={maySeek ? control.seek : undefined} /> : null}
        {can.volume && !refused ? <PlaybackBarVolume volume={volume} name={name} /> : null}
        {cue}
      </div>
      {messages}
    </>
  );
}
