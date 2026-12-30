import type { SpotifyReceiverState, SpotifySettings, SpotifyTarget } from '../api';
import { toIso } from './ids';

/** How long the mock's first download of the receiver software takes. */
export const SPOTIFY_DOWNLOAD_MS = 1500;
const BUILD_LIFETIME_MS = 90 * 24 * 60 * 60 * 1000;
const BUILD_VERSION = '1.4.2';

type TargetRef = SpotifyTarget['target'];

export interface MockSpotifySeed {
  /** A key is set and the receiver software is ready. */
  readonly keySet?: boolean;
  readonly visible?: readonly TargetRef[];
  /** A Spotify session runs on these. */
  readonly playing?: readonly TargetRef[];
  /** Another session uses these. */
  readonly busy?: readonly TargetRef[];
}

/** What the store knows about a speaker or room; null when it does not exist. */
export interface TargetPlace {
  readonly name: string;
  readonly online: boolean;
}

const refKey = (ref: TargetRef) => `${ref.kind}:${ref.id}`;

/**
 * The Spotify experiment of the mock (FR-AUDIO-004): off unless the scenario seeds it. It keeps that a key is set,
 * never the key.
 */
export class MockSpotify {
  readonly enabled: boolean;
  private keySet: boolean;
  private readyAt: number;
  private forced: SpotifyReceiverState | null = null;
  private readonly visible: Map<string, TargetRef>;
  private readonly playing: Set<string>;
  private readonly busy: Set<string>;

  constructor(
    seed: MockSpotifySeed | undefined,
    private readonly place: (ref: TargetRef) => TargetPlace | null,
  ) {
    this.enabled = seed !== undefined;
    this.keySet = seed?.keySet ?? false;
    this.readyAt = 0;
    this.visible = new Map((seed?.visible ?? []).map((ref) => [refKey(ref), ref]));
    this.playing = new Set((seed?.playing ?? []).map(refKey));
    this.busy = new Set((seed?.busy ?? []).map(refKey));
  }

  setKey(): void {
    // Replacing the key keeps the installed build.
    if (!this.keySet) {
      this.readyAt = Date.now() + SPOTIFY_DOWNLOAD_MS;
    }
    this.keySet = true;
  }

  removeKey(): void {
    this.keySet = false;
    this.playing.clear();
  }

  /** Mock-only: holds the receiver software in one state; null returns to the normal course. */
  setReceiverState(state: SpotifyReceiverState | null): void {
    this.forced = state;
  }

  setVisible(ref: TargetRef, visible: boolean): void {
    if (visible) {
      this.visible.set(refKey(ref), ref);
    } else {
      this.visible.delete(refKey(ref));
      this.playing.delete(refKey(ref));
    }
  }

  private receiverState(): SpotifyReceiverState {
    if (this.forced) {
      return this.forced;
    }
    if (!this.keySet) {
      return 'none';
    }
    return Date.now() < this.readyAt ? 'downloading' : 'ready';
  }

  settings(): SpotifySettings {
    if (!this.enabled) {
      return { enabled: false, keySet: false, receiver: { state: 'none' }, targets: [] };
    }
    const state = this.receiverState();
    const installed = state === 'ready' || state === 'expired';
    const targets = [...this.visible.values()].flatMap((target): SpotifyTarget[] => {
      const found = this.place(target);
      return found ? [{ target, name: found.name, state: this.targetState(target, found, state) }] : [];
    });
    targets.sort((a, b) =>
      a.target.kind !== b.target.kind
        ? a.target.kind === 'speaker'
          ? -1
          : 1
        : a.name.toLowerCase().localeCompare(b.name.toLowerCase()),
    );
    return {
      enabled: true,
      keySet: this.keySet,
      receiver: {
        state,
        ...(installed ? { version: BUILD_VERSION, expiresAt: toIso(Date.now() + BUILD_LIFETIME_MS) } : {}),
      },
      targets,
    };
  }

  private targetState(ref: TargetRef, found: TargetPlace, receiver: SpotifyReceiverState): SpotifyTarget['state'] {
    if (!this.keySet || receiver !== 'ready') {
      return 'stopped';
    }
    if (this.playing.has(refKey(ref))) {
      return 'playing';
    }
    if (this.busy.has(refKey(ref))) {
      return 'busy';
    }
    return found.online ? 'visible' : 'offline';
  }
}
