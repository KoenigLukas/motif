import type { PlaybackSession, SourceStatus } from '../api';
import { newId } from './ids';
import { sampleBytes } from './libraryFiles';
import type { MockPlayback } from './playback';
import type { MockStore } from './store';

/** The transport controls of `PlaybackSession.controls`, in the server's order. */
export type MockPhoneControl = NonNullable<PlaybackSession['controls']>[number];
const ALL_CONTROLS: readonly MockPhoneControl[] = ['pause', 'resume', 'next', 'previous'];

/** The song of a phone (schema `BluetoothTrack` without the server's `coverId`). */
export interface MockPhoneSong {
  readonly title?: string;
  readonly artist?: string;
}

export type MockCoverPicture = 'png' | 'jpeg';

export interface MockPhoneOptions {
  /** `obey` (default) does what it is told; `silent` does not react, so a control answers `504 phone_no_response`. */
  readonly mode?: 'obey' | 'silent';
  /** The controls the phone's player takes; all four by default. */
  readonly controls?: readonly MockPhoneControl[];
  /** Whether a song the phone skips to brings a cover (default true). */
  readonly covers?: boolean;
  /** How long after that song's title its cover arrives (default 500 ms, ADR 0125 point 4). */
  readonly coverDelayMs?: number;
  /** How long a silent phone is waited for (default 3000 ms, as on the server). */
  readonly timeoutMs?: number;
}

export interface MockCover {
  readonly id: string;
  readonly mime: 'image/png' | 'image/jpeg';
  readonly bytes: Uint8Array;
}

/** Whether a source status says that the phone of a Bluetooth session is connected (D-243). */
export const phoneStatus = (status: SourceStatus): boolean => status === 'connected' || status === 'paused';

// Two 64 x 64 pictures (a disc on a plain ground), so that a new song visibly gets another cover.
const COVERS = [
  'iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAIAAAAlC+aJAAAApElEQVR42u3ZURWAIAxG4T+OIUxiCNMZyxBWgDFhG/ecBbjfG2w6zjv1CAAAAAAAAAAAAIDXvM/VMhEBjenuDC1Jd2Robf24QWvTxxkKUm82KE69zbAf4Nd6g0HR6nsNOwGm1XcZtgFMrm83AAAAAAAAAAAAAOA5nQLAlzIAIP1WgsVWDED63WiF7XSF+0CRC02FG1mRKyWHbgAAAAAAAABAwvkA61nAlxBL0pEAAAAASUVORK5CYII=',
  'iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAIAAAAlC+aJAAAApElEQVR42u3ZURWAIAxG4T+OSQxhCIOZxFhWgDFhG/ecBbjfG2y6jjP1CAAAAAAAAAAAAIDX3O/TMhEBjenuDC1Jd2Robf24QWvTxxkKUm82KE69zbAf4Nd6g0HR6nsNOwGm1XcZtgFMrm83AAAAAAAAAAAAAOA5nQLAlzIAIP1WgsVWDED63WiF7XSF+0CRC02FG1mRKyWHbgAAAAAAAABAwvkALP3SuED7LBgAAAAASUVORK5CYII=',
].map((text) => Uint8Array.from(atob(text), (c) => c.charCodeAt(0)));

interface PhoneState {
  options: Required<MockPhoneOptions>;
  /** Names the current song to a cover upload; undefined without a song. */
  trackId?: string;
  cover?: MockCover;
  songs: number;
}

/**
 * The phones of the mock's Bluetooth sessions (FR-AUDIO-023, ADR 0125): their song, cover, state
 * and controls, as the capture node would report them. A phone's change is an event of its own and
 * never part of a control's answer.
 */
export class MockPhones {
  private readonly phones = new Map<string, PhoneState>();

  constructor(
    private readonly store: MockStore,
    private readonly playback: MockPlayback,
    seeds: readonly PlaybackSession[],
  ) {
    for (const session of seeds) {
      const coverId = session.bluetoothTrack?.coverId;
      if (coverId !== undefined) {
        const phone = this.state(session.id);
        phone.trackId = newId(0);
        phone.cover = { id: coverId, mime: 'image/png', bytes: COVERS[0]! };
      }
    }
  }

  private state(sessionId: string): PhoneState {
    let phone = this.phones.get(sessionId);
    if (phone === undefined) {
      phone = {
        options: { mode: 'obey', controls: ALL_CONTROLS, covers: true, coverDelayMs: 500, timeoutMs: 3000 },
        songs: 1,
      };
      this.phones.set(sessionId, phone);
    }
    return phone;
  }

  options(sessionId: string): Required<MockPhoneOptions> {
    return this.state(sessionId).options;
  }

  /**
   * `PlaybackSession.controls`: all four for a live file session, the phone's for a connected phone and
   * Spotify's for its session, none while it names no song.
   */
  controlsOf(session: PlaybackSession): MockPhoneControl[] {
    if (!phoneStatus(session.sourceStatus) || (session.source.kind === 'spotify' && !session.spotifyTrack)) {
      return [];
    }
    if (session.source.kind === 'file') {
      return session.lifecycle === 'active' ? [...ALL_CONTROLS] : [];
    }
    if (session.lifecycle !== 'active' && session.lifecycle !== 'starting') {
      return [];
    }
    const { controls } = this.state(session.id).options;
    return ALL_CONTROLS.filter((control) => controls.includes(control));
  }

  /** The cover `coverId` names, only while it is the current one of a connected, live phone or Spotify session. */
  cover(session: PlaybackSession, coverId: string): MockCover | undefined {
    if (session.source.kind === 'spotify') {
      // One of the mock's own two pictures, by the song.
      return session.spotifyTrack?.coverId === coverId
        ? { id: coverId, mime: 'image/png', bytes: COVERS[coverId.endsWith('2') ? 1 : 0]! }
        : undefined;
    }
    const cover = this.phones.get(session.id)?.cover;
    const current = this.connected(session) && session.bluetoothTrack?.coverId === coverId;
    return current && cover?.id === coverId ? cover : undefined;
  }

  /** Control: how the phone behaves. Changed controls publish a change without a new incarnation. */
  configure(sessionId: string, options: MockPhoneOptions): void {
    const session = this.require(sessionId);
    const phone = this.state(sessionId);
    const before = this.controlsOf(session).join();
    phone.options = { ...phone.options, ...options };
    if (this.controlsOf(session).join() !== before) {
      this.playback.emitChanged(session);
    }
  }

  /**
   * Control: the phone plays another song, or names none (`{}`), without a cover until `setCover`.
   * Emits `playbackSession` changed only for a new value, and leaves the incarnation as it is (D-237).
   * Returns the song's track ID, undefined without a song.
   */
  setTrack(sessionId: string, song: MockPhoneSong): string | undefined {
    const session = this.requireConnected(sessionId);
    const phone = this.state(sessionId);
    const { title, artist } = song;
    const before = session.bluetoothTrack;
    if (before?.title === title && before?.artist === artist) {
      return phone.trackId;
    }
    delete phone.cover;
    if (title === undefined && artist === undefined) {
      delete phone.trackId;
      delete session.bluetoothTrack;
    } else {
      phone.trackId = newId(this.store.getWorld().now());
      session.bluetoothTrack = { ...(title === undefined ? {} : { title }), ...(artist === undefined ? {} : { artist }) };
    }
    this.playback.emitChanged(session);
    return phone.trackId;
  }

  /**
   * Control: the cover of the song `trackId` (default the current one) arrives, as another change of
   * the session. False when that song is no longer the current one (`409 stale_track` on the server).
   */
  setCover(sessionId: string, cover: { readonly trackId?: string; readonly picture?: MockCoverPicture } = {}): boolean {
    const session = this.require(sessionId);
    const phone = this.state(sessionId);
    const trackId = cover.trackId ?? phone.trackId;
    if (!this.connected(session) || session.bluetoothTrack === undefined || trackId !== phone.trackId) {
      return false;
    }
    const id = newId(this.store.getWorld().now());
    phone.cover =
      cover.picture === 'jpeg'
        ? { id, mime: 'image/jpeg', bytes: sampleBytes('jpeg', 64) }
        : { id, mime: 'image/png', bytes: COVERS[phone.songs % COVERS.length]! };
    session.bluetoothTrack = { ...session.bluetoothTrack, coverId: id };
    this.playback.emitChanged(session);
    return true;
  }

  /** Control: the user pauses or resumes on the phone; the source status follows (D-243). */
  setPlayback(sessionId: string, state: 'playing' | 'paused'): void {
    this.requireConnected(sessionId);
    this.playback.setSessionState(sessionId, { sourceStatus: state === 'paused' ? 'paused' : 'connected' });
  }

  /**
   * What an obeying phone, or Spotify, does for a confirmed control, sent as its own event after the
   * answer. Previous starts the song again, which a phone does not report.
   */
  obey(sessionId: string, control: MockPhoneControl): void {
    setTimeout(() => {
      const session = this.playback.find(sessionId);
      if (session?.source.kind === 'spotify') {
        this.obeySpotify(session, control);
        return;
      }
      if (session === undefined || !this.connected(session)) {
        return;
      }
      if (control === 'pause' || control === 'resume') {
        this.setPlayback(sessionId, control === 'pause' ? 'paused' : 'playing');
      } else if (control === 'next') {
        const phone = this.state(sessionId);
        phone.songs += 1;
        const trackId = this.setTrack(sessionId, { title: `Mock song ${phone.songs}`, artist: 'Mock artist' });
        if (phone.options.covers) {
          setTimeout(() => {
            if (this.playback.find(sessionId) === session) {
              this.setCover(sessionId, { trackId });
            }
          }, phone.options.coverDelayMs);
        }
      }
    }, 0);
  }

  private obeySpotify(session: PlaybackSession, control: MockPhoneControl): void {
    if (!phoneStatus(session.sourceStatus)) {
      return;
    }
    if (control === 'pause' || control === 'resume') {
      this.playback.setSessionState(session.id, { sourceStatus: control === 'pause' ? 'paused' : 'connected' });
    } else if (control === 'next') {
      const phone = this.state(session.id);
      phone.songs += 1;
      const song = String(phone.songs).padStart(16, '0');
      session.spotifyTrack = {
        title: `Mock song ${phone.songs}`,
        artist: 'Mock artist',
        url: `https://open.spotify.com/track/mockNext${song.slice(2)}`,
        coverId: newId(this.store.getWorld().now()),
      };
      this.playback.emitChanged(session);
    }
  }

  /** The source left the phone: song and cover go with it (the reconnecting phone sends them again). */
  clear(session: PlaybackSession): void {
    delete session.bluetoothTrack;
    const phone = this.phones.get(session.id);
    delete phone?.trackId;
    delete phone?.cover;
  }

  drop(sessionId: string): void {
    this.phones.delete(sessionId);
  }

  private connected(session: PlaybackSession): boolean {
    const live = session.lifecycle === 'starting' || session.lifecycle === 'active';
    return session.source.kind === 'bluetooth' && live && phoneStatus(session.sourceStatus);
  }

  private require(sessionId: string): PlaybackSession {
    const session = this.playback.find(sessionId);
    if (session === undefined) {
      throw new RangeError(`No playback session ${sessionId}`);
    }
    return session;
  }

  private requireConnected(sessionId: string): PlaybackSession {
    const session = this.require(sessionId);
    if (!this.connected(session)) {
      throw new RangeError(`Session ${sessionId} has no connected Bluetooth phone`);
    }
    return session;
  }
}
