import type { PlaybackSession } from '../../../api';

/** What a playback can do now. The bar draws a control exactly when it is offered here. */
export interface PlaybackAbilities {
  /** Pause while it sounds, Resume while it is paused, null when it offers neither. */
  readonly toggle: 'pause' | 'resume' | null;
  readonly next: boolean;
  readonly previous: boolean;
  /** What Next and Previous move by, for their names: the files of a queue, or the songs of a phone. */
  readonly skips: 'file' | 'song';
  readonly seek: boolean;
  /** Shuffle and Repeat: only a queue of files has them. */
  readonly shuffle: boolean;
  readonly repeat: boolean;
  /** The time in the song is known. */
  readonly position: boolean;
  /** The Master of a room or group, or the level of a single speaker. */
  readonly volume: boolean;
  readonly stop: boolean;
}

/**
 * The one place that knows what a playback offers; nothing in the bar asks for the kind of source.
 * The server names the transport controls that work now (`controls`, FR-AUDIO-023): all of them for a
 * file (QU-15), and what a phone takes. Only a file has a time to show and to seek in.
 */
export function playbackAbilities(session: PlaybackSession): PlaybackAbilities {
  const { canControl, controls, file, lifecycle, sourceStatus } = session;
  const running = lifecycle === 'active' || lifecycle === 'starting';
  const state =
    !canControl || lifecycle !== 'active' ? null : sourceStatus === 'connected' ? 'pause' : sourceStatus === 'paused' ? 'resume' : null;
  const offers = (control: NonNullable<typeof controls>[number]) =>
    state !== null && (controls?.includes(control) ?? file !== undefined);
  const transport = state !== null && file !== undefined;
  const position = transport && file.mediaPositionMs != null;
  return {
    toggle: state !== null && offers(state) ? state : null,
    next: offers('next'),
    previous: offers('previous'),
    skips: file === undefined ? 'song' : 'file',
    seek: transport && file.mediaDurationMs != null,
    shuffle: transport,
    repeat: transport,
    position,
    volume: running && (session.masterVolume != null || session.members.length === 1),
    stop: canControl,
  };
}
