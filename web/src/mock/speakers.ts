
export type MockSpeakerOutput = { readonly id: string; readonly label: string };
export type MockLogLevel = 'debug' | 'info' | 'warning' | 'error';
export interface MockLogLine {
  readonly receivedAt: string;
  readonly level: MockLogLevel;
  readonly text: string;
}

/** The cleanup answer an online member gives when its session is stopped (FR-PLAY-002, FR-SPKR-005); `refused` is Stop failed. */
export type MockStopResult = 'confirmed' | 'unconfirmed' | 'refused';

/** Starting state of one adopted speaker, as a scenario seeds it. */
export interface MockSpeakerSeed {
  readonly id: string;
  readonly name: string;
  readonly description: string | null;
  /** The assigned room, or null for "no room". */
  readonly roomId: string | null;
  readonly online: boolean;
  /** Administrators only in the representation; null when the node never sent one. */
  readonly lastHeartbeatAt: string | null;
  /** A recent refused identity claim (administrators only in the representation). */
  readonly identityConflict?: { readonly at: string; readonly address: string } | null;
  readonly savedVolume: number;
  /** The outputs the node offers; empty when the node reports none. */
  readonly outputs: readonly MockSpeakerOutput[];
  readonly selectedOutputId: string | null;
  /** Stored log lines, oldest first; null means the speaker never uploaded logs. */
  readonly logs: readonly MockLogLine[] | null;
}

/** One adopted speaker in the store. Everything except `id` can change. */
export interface MockSpeaker {
  readonly id: string;
  name: string;
  description: string | null;
  roomId: string | null;
  online: boolean;
  lastHeartbeatAt: string | null;
  identityConflict: { at: string; address: string } | null;
  savedVolume: number;
  outputs: MockSpeakerOutput[];
  selectedOutputId: string | null;
  logs: MockLogLine[] | null;
}

export function speakerFromSeed(seed: MockSpeakerSeed): MockSpeaker {
  return {
    id: seed.id,
    name: seed.name,
    description: seed.description,
    roomId: seed.roomId,
    online: seed.online,
    lastHeartbeatAt: seed.lastHeartbeatAt,
    identityConflict: seed.identityConflict ? { ...seed.identityConflict } : null,
    savedVolume: seed.savedVolume,
    outputs: structuredClone([...seed.outputs]),
    selectedOutputId: seed.selectedOutputId,
    logs: seed.logs === null ? null : structuredClone([...seed.logs]),
  };
}
