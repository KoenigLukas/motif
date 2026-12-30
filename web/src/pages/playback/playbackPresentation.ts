import type { IntlShape } from 'react-intl';
import type { PlaybackSession } from '../../api';

/** The origin name after a failed origin read (PB-3), in the active language. */
export function originNameAfterFailedRead(intl: IntlShape): string {
  return intl.formatMessage({ id: 'shell.playback.originFallback' });
}

/** The kind of source: "Bluetooth", "Plays from Spotify" or "Songs". Never `source.displayName`, which the server sets to the target's name. */
export function sessionSourceLabel(intl: IntlShape, session: PlaybackSession): string {
  switch (session.source.kind) {
    case 'bluetooth':
      return intl.formatMessage({ id: 'shell.playback.sourceBluetooth' });
    case 'spotify':
      return intl.formatMessage({ id: 'shell.playback.sourceSpotify' });
    default:
      return intl.formatMessage({ id: 'shell.playback.sourceFile' });
  }
}

/**
 * Maps PlaybackSession.lifecycle and sourceStatus to the words of its state (ia.md section 5).
 * A waiting source is never presented as "Playing" (FR-APP-016).
 */
export function sessionStatusText(intl: IntlShape, session: PlaybackSession): string {
  const text = (
    key: 'starting' | 'stopping' | 'ending' | 'waiting' | 'playing' | 'paused' | 'reconnectWait' | 'filesWait' | 'sourceError',
  ): string => intl.formatMessage({ id: `shell.playback.status.${key}` });
  switch (session.lifecycle) {
    case 'starting':
      return text('starting');
    case 'stopping':
      return text('stopping');
    case 'ending':
      return text('ending');
    case 'active':
      switch (session.sourceStatus) {
        case 'waiting':
          return text('waiting');
        case 'connected':
          return text('playing');
        case 'paused':
          return text('paused');
        case 'reconnect_wait':
          return text(session.source.kind === 'file' ? 'filesWait' : 'reconnectWait');
        case 'source_error':
          return text('sourceError');
      }
  }
}

/** Its state says "phone", so the source "Bluetooth" beside it would only repeat it (ADR 0119). */
export function waitsForPhone(session: Pick<PlaybackSession, 'lifecycle' | 'source' | 'sourceStatus'>): boolean {
  if (session.source.kind === 'file') return false;
  return session.lifecycle === 'active' && (session.sourceStatus === 'waiting' || session.sourceStatus === 'reconnect_wait');
}

/** The `SoundWave` of a session (ADR 0119): it moves only while the source sounds and is a dotted line while nothing sounds yet. */
export function sessionWave(session: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus'>): 'moving' | 'still' | 'flat' {
  if (session.lifecycle !== 'active') return 'flat';
  if (session.sourceStatus === 'connected') return 'moving';
  return session.sourceStatus === 'paused' ? 'still' : 'flat';
}

/** Newest `startedAt` first, ties by `id`; the contract gives no order. */
export function sortSessionsNewestFirst(
  sessions: readonly PlaybackSession[],
): readonly PlaybackSession[] {
  return [...sessions].sort((a, b) => {
    const delta = Date.parse(b.startedAt) - Date.parse(a.startedAt);
    if (delta !== 0 && !Number.isNaN(delta)) {
      return delta;
    }
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });
}

/** "anna, since 14:05", or "Since 14:05" when `startedBy` is null. */
export function sessionStartedLabel(intl: IntlShape, session: PlaybackSession): string {
  const date = new Date(session.startedAt);
  const time = Number.isNaN(date.getTime())
    ? session.startedAt
    : intl.formatTime(date, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  return session.startedBy
    ? intl.formatMessage({ id: 'shell.playback.startedBy' }, { name: session.startedBy.username, time })
    : intl.formatMessage({ id: 'shell.playback.startedAt' }, { time });
}

/** PB-4: a session the signed-in user started that carries a pairing attempt. */
export function hasPairingCue(session: PlaybackSession, meId: string | null | undefined): boolean {
  return (
    meId !== undefined &&
    meId !== null &&
    session.bluetoothPairing !== undefined &&
    session.bluetoothPairing !== null &&
    session.startedBy?.id === meId
  );
}
