import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callWithApi, readRememberedPhones, serverNow, type PlaybackSession } from '../../../api';
import { Alert, IconButton, Message } from '../../../components';
import { useResource } from '../../../hooks/useResource';
import { useLatest, useServerNow } from '../../../hooks/useTimers';
import { PauseIcon, PlayIcon, SkipBackIcon, SkipForwardIcon } from '../../../icons';
import { useSession } from '../../../session/SessionContext';
import type { SessionSlotContext } from '../PlaybackSessionSlots';
import { countdownText, formatTimeOfDay } from '../sessionText';
import { playbackAbilities } from './PlaybackBarAbilities';
import { useFileControl } from './PlaybackBarFile';
import { PlayerWords } from './PlayerWords';
import { ReconnectLine } from './ReconnectLine';
import { skipName } from './skipName';
import vhStyles from '../../../components/visuallyHidden.module.css';
import { KeysWithStop } from './StopPlace';
import styles from './PlainPlayer.module.css';

/**
 * The Bluetooth name the phone sees: the capture speaker's (`sourceSpeakerId`, which need not be the
 * first member since places are added, FR-PLAY-013); then the first member's, the origin's as a last resort.
 */
function captureNameOf(session: PlaybackSession, originName: string | null): string | null {
  const capture = session.members.find((member) => member.speaker.id === session.sourceSpeakerId) ?? session.members[0];
  return capture?.speaker.name ?? (session.origin.kind === 'speaker' ? originName : null);
}

/**
 * How the starter gets a phone connected (FR-AUDIO-024). With one of their phones remembered on the capture
 * speaker motif connects to the last used one; without one, or while the list is not read, the phone does.
 */
function StarterGuide({ speakerId, captureName }: { readonly speakerId: string | undefined; readonly captureName: string | null }) {
  const intl = useIntl();
  const { api } = useSession();
  const phones = useResource((signal) => callWithApi(api, (client) => readRememberedPhones(client, signal)));
  // The list is ordered by last use.
  const known =
    phones.state.status === 'ready' && speakerId !== undefined
      ? phones.state.data.find((phone) => phone.speaker?.id === speakerId)
      : undefined;
  if (known) {
    const phone = known.name ?? intl.formatMessage({ id: 'playback.session.yourPhone' });
    return (
      <>
        <p className={styles.text}>
          {captureName
            ? intl.formatMessage({ id: 'playback.session.knownPhoneHint' }, { phone, name: captureName })
            : intl.formatMessage({ id: 'playback.session.knownPhoneHintPlain' }, { phone })}
        </p>
        <p className={styles.hint}>{intl.formatMessage({ id: 'playback.session.otherPhoneHint' })}</p>
      </>
    );
  }
  return (
    <>
      <p className={styles.text}>
        {captureName
          ? intl.formatMessage({ id: 'playback.session.bluetoothHint' }, { name: captureName })
          : intl.formatMessage({ id: 'playback.session.bluetoothHintPlain' })}
      </p>
      <p className={styles.hint}>{intl.formatMessage({ id: 'playback.session.forgetHint' })}</p>
    </>
  );
}

/** What a phone has to do to join (SP-15 to SP-19): the way there, the time left and the pairing code. */
function WaitingPanel({
  context,
  pairing,
  announce,
}: {
  readonly context: SessionSlotContext;
  readonly pairing: ReactNode;
  readonly announce: (text: string) => void;
}) {
  const intl = useIntl();
  const { session, originName, isStarter } = context;
  const deadline = session.sourceDeadlineAt ?? null;
  const [firstReadAt] = useState(serverNow);
  const now = useServerNow(1000, deadline !== null);
  const text = countdownText(intl, deadline, now, firstReadAt);

  // SP-16: "1 minute left" and "15 seconds left" are announced once each, politely.
  const spoken = useRef<{ minute: boolean; quarter: boolean }>({ minute: false, quarter: false });
  useEffect(() => {
    if (!deadline || text === null) {
      return;
    }
    const left = new Date(deadline).getTime() - now;
    if (left > 0 && left <= 15_000 && !spoken.current.quarter) {
      spoken.current = { minute: true, quarter: true };
      announce(intl.formatMessage({ id: 'playback.session.secondsLeft' }));
    } else if (left > 15_000 && left <= 60_000 && !spoken.current.minute) {
      spoken.current.minute = true;
      announce(intl.formatMessage({ id: 'playback.session.minuteLeft' }));
    }
  }, [deadline, now, text, announce, intl]);

  // A phone that shows its number has found its way here: the number is all that counts then.
  const { bluetoothPairing } = session;
  const isPairing =
    isStarter &&
    bluetoothPairing != null &&
    bluetoothPairing.status !== 'failed' &&
    new Date(bluetoothPairing.expiresAt).getTime() > now;
  if (isPairing) {
    return (
      <div className={styles.waiting} data-region="waiting" data-pairing="">
        {pairing}
      </div>
    );
  }
  const starter = session.startedBy?.username;
  const captureName = captureNameOf(session, originName);
  return (
    <div className={styles.waiting} data-region="waiting">
      {isStarter ? (
        <StarterGuide key={session.id} speakerId={session.sourceSpeakerId} captureName={captureName} />
      ) : (
        <p className={styles.text}>
          {starter
            ? intl.formatMessage({ id: 'playback.session.waitingFor' }, { name: starter })
            : intl.formatMessage({ id: 'playback.session.waitingForPhone' })}
        </p>
      )}
      {text ? <p className={styles.countdown}>{text}</p> : null}
      {pairing}
    </div>
  );
}

/** The transport `playbackAbilities` offers, for a playback without a queue. */
function PlainKeys({ context, name }: { readonly context: SessionSlotContext; readonly name: string }) {
  const { session, refresh, keyStart } = context;
  const intl = useIntl();
  const control = useFileControl(session);
  const { pending, error } = control;
  // The answer is shown by a read (FR-APP-006): the control reads the shell's list, the page its own playback.
  const latestRefresh = useLatest(refresh);
  const isBusy = control.isSending;
  const wasBusy = useRef(false);
  useEffect(() => {
    if (wasBusy.current && !isBusy) latestRefresh.current();
    wasBusy.current = isBusy;
  }, [isBusy, latestRefresh]);
  const can = playbackAbilities(session);
  const isRemoved = error?.kind === 'removed';
  const target = { target: name };
  const hasKeys = !isRemoved && (can.toggle !== null || can.next || can.previous);
  const press = (own: boolean, action: () => void) => {
    const inert = control.waitSeconds > 0 || (pending !== null && !own);
    return {
      variant: 'quiet' as const,
      'aria-disabled': inert || undefined,
      isPending: own,
      onPress: inert ? () => undefined : action,
    };
  };
  return (
    <>
      {error ? <Message variant={error.kind === 'unconfirmed' ? 'warning' : 'danger'} title={error.text} /> : null}
      <KeysWithStop context={context}>
        <div className={styles.keyRow}>
          {keyStart}
          {hasKeys ? (
            <div
              role="group"
              className={styles.keys}
              aria-label={intl.formatMessage({ id: 'components.transport.group' }, target)}
              data-region="transport"
            >
              {can.previous ? (
                <IconButton
                  {...press(pending === 'previous', control.pressPrevious)}
                  className={styles.previous}
                  aria-label={skipName(intl, can, 'previous', pending === 'previous', name)}
                  tooltip={intl.formatMessage({ id: 'components.transport.previous' })}
                >
                  <SkipBackIcon />
                </IconButton>
              ) : null}
              {can.toggle ? (
                <IconButton
                  {...press(false, control.press)}
                  className={styles.play}
                  aria-label={intl.formatMessage(
                    { id: `components.transport.${can.toggle}Name` },
                    target,
                  )}
                  tooltip={intl.formatMessage({
                    id: can.toggle === 'pause' ? 'common.action.pause' : 'components.transport.resume',
                  })}
                >
                  {can.toggle === 'pause' ? <PauseIcon /> : <PlayIcon />}
                </IconButton>
              ) : null}
              {can.next ? (
                <IconButton
                  {...press(pending === 'next', control.pressNext)}
                  className={styles.next}
                  aria-label={skipName(intl, can, 'next', pending === 'next', name)}
                  tooltip={intl.formatMessage({ id: 'common.action.next' })}
                >
                  <SkipForwardIcon />
                </IconButton>
              ) : null}
            </div>
          ) : (
            <span />
          )}
          {keyStart ? <span className={styles.balance} aria-hidden="true" /> : null}
        </div>
      </KeysWithStop>
    </>
  );
}

/**
 * The song and the keys of a playback without a queue, music from a phone or from Spotify (PB-9). What it offers comes from
 * `playbackAbilities`; while it waits for its phone the way to connect stands in place of the keys.
 */
export function PlainPlayer({
  context,
  pairing,
  announce,
}: {
  readonly context: SessionSlotContext;
  readonly pairing: ReactNode;
  readonly announce: (text: string) => void;
}) {
  const intl = useIntl();
  const { session, originName } = context;
  const { sourceStatus } = session;
  return (
    <section
      className={styles.section}
      aria-labelledby={context.headingId}
      data-region="now-playing"
    >
      <PlayerWords session={session} attachStop={context.isPhone ? context.attachStop : undefined} />
      {sourceStatus === 'source_error' ? (
        <Alert variant="danger" title={intl.formatMessage({ id: 'playback.session.sourceFailed' })} />
      ) : null}
      {sourceStatus === 'reconnect_wait' ? <ReconnectLine session={session} /> : null}
      {sourceStatus === 'paused' && session.source.kind === 'spotify' && session.sourceDeadlineAt ? (
        <p className={styles.hint}>
          {intl.formatMessage(
            { id: 'playback.session.freeIfPaused' },
            { time: formatTimeOfDay(intl, session.sourceDeadlineAt) },
          )}
        </p>
      ) : null}
      {sourceStatus === 'waiting' ? <WaitingPanel context={context} pairing={pairing} announce={announce} /> : null}
      <PlainKeys context={context} name={originName ?? intl.formatMessage({ id: 'playback.file.thisPlayback' })} />
      <p className={vhStyles.visuallyHidden}>
        {sourceStatus === 'connected' ? intl.formatMessage({ id: 'playback.session.phoneConnected' }) : null}
      </p>
    </section>
  );
}
