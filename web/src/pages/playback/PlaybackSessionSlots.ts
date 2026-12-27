import { createElement, type ReactNode } from 'react';
import type { PlaybackSession, Queue, SessionMember, StopResult } from '../../api';
import { FileAppend } from './FileAppend';
import { FileQueue } from './FileQueue';
import { FileSession } from './FileSession';
import type { AttachPlace } from './player/usePlayerPlaces';
import { SessionPairing } from './SessionPairing';
import { SessionStop, SessionStopResult } from './SessionStop';
import { SessionMasterVolume, SessionMemberVolume } from './SessionVolume';

/** What the session view hands to the controls in its slots. */
export interface SessionSlotContext {
  /** The session as the server last returned it. */
  readonly session: PlaybackSession;
  /** The origin's name (PB-3), or null until the origin read answers. */
  readonly originName: string | null;
  /** The h1 with the place: it names the region of the player. */
  readonly headingId: string;
  /** The viewer started this session (`startedBy.id` equals `Me.id`). */
  readonly isStarter: boolean;
  /** Re-reads the session silently (after a refusal, FR-APP-006). */
  readonly refresh: () => void;
  /** Shows a server-confirmed session (the `200 PlaybackSession` of a volume or pairing answer). */
  readonly setSession: (session: PlaybackSession) => void;
  /** A `200 StopResult` of this tab's Stop: the view turns to the ended state and keeps the result (PB-14). */
  readonly endAfterStop: (result: StopResult) => void;
  /** An action answered `404`: the view turns to the ended state with the override text (E3, PB-17). */
  readonly markGone: () => void;
  /** A re-read shows the session `ending`: the view turns to the ended state (E1, PB-16). */
  readonly markEnded: () => void;
  /**
   * This tab's Next at the last song was accepted (queue QU-5): the end that follows (`ending`, or a
   * `404` re-read, also after `stopping`) reads "Playback finished." unless this tab's Stop ends it.
   * `endedNow`: the answer itself was `ending`, so the view ends at once.
   */
  readonly markFinishing: (endedNow: boolean) => void;
  /** This tab's Stop was refused by a speaker: the end that follows is a stop, whatever the last file was doing. */
  readonly markStopRefused: () => void;
  /** E1 of the file controls: the named members carry "Check this speaker" while the read is this incarnation. */
  readonly markUnconfirmed: (speakerIds: readonly string[], incarnation: number) => void;
  /** A polite status in the view's live region (once per change). */
  readonly announce: (text: string) => void;
  /** Phone: Shuffle and Repeat stand at the head of the queue, the keys of the sheets at the ends of the transport row. */
  readonly isPhone?: boolean;
  /** The place of Stop: beside the song on a phone, whose key row is full, else behind the keys (D-266). */
  readonly attachStop?: AttachPlace;
  /** Phone: the key that opens the speakers. */
  readonly keyStart?: ReactNode;
  /** Phone: the key that opens the queue. */
  readonly keyEnd?: ReactNode;
  /** The queue is in the page now; false while its sheet is closed. */
  readonly isQueueShown?: boolean;
  /** The speakers are in the page now; false while their sheet is closed. */
  readonly isSpeakersShown?: boolean;
  /** Where a notice of the queue or of a speaker is drawn that comes while its sheet is closed. */
  readonly noticeHost?: HTMLElement | null;
  /** Where the name of the library is drawn; undefined: nowhere. */
  readonly libraryHost?: HTMLElement | null;
}

/** What a paired re-read found: both fresh values, or neither (gone: the session no longer exists; failed: gone is false). */
export interface QueueReread {
  readonly session: PlaybackSession | null;
  readonly queue: Queue | null;
  readonly gone: boolean;
}

/** The song a user pressed in the queue, as the list on screen showed it. */
export interface QueuePlayTarget {
  readonly position: number;
  readonly queueRevision: number;
  readonly incarnation: number;
}

/** What the queue has to say about a press: a newer queue, or a file that cannot be opened. */
export type QueuePlayOutcome = 'conflict' | 'unsupported' | undefined;

/**
 * What the file queue slot gets (C6.10, queue QU-7 to QU-12): the queue the file part read with
 * the session (QU-1, QU-16), and the hooks that keep one request per session in flight (QU-4).
 */
export interface FileQueueSlotContext extends SessionSlotContext {
  /** The queue as the server last returned it (`getQueue` or an `editQueue` answer). */
  readonly queue: Queue;
  /** Shows a server-confirmed queue (the `200 Queue` of an edit). */
  readonly setQueue: (queue: Queue) => void;
  /**
   * Plays the pressed song (`playQueueItem`, QU-18); other refusals are shown by the player. `target` is asked
   * when the turn comes, after the edits on their way; null sends nothing.
   */
  readonly playItem: (target: () => QueuePlayTarget | null) => Promise<QueuePlayOutcome>;
  /** Re-reads the session and the queue together, silently (QU-12, QU-16). */
  readonly rereadQueue: () => Promise<QueueReread>;
  /** Next, Previous, a seek or a pressed song is in flight: every queue edit is disabled (QU-4). */
  readonly transportPending: boolean;
  /** The transport is disabled with its reason shown (rate limit, no answer): Shuffle is too. */
  readonly transportBlocked: boolean;
  /** Where Shuffle is drawn (the first place of the transport row); null: no transport, no Shuffle. */
  readonly shuffleHost: HTMLElement | null;
  /** Controls at the head of the queue, before Add songs: Shuffle's place and Repeat on a phone. */
  readonly headTools?: ReactNode;
  /** Runs a queue request when the one before it, of the transport or the queue, is done (QU-4). */
  readonly takeTurn: <T>(task: () => Promise<T>) => Promise<T>;
  /** The session can take edits (`lifecycle` `active` and the transport not removed). */
  readonly editable: boolean;
}

/** What the stop result slot gets: the result of this tab's Stop and a way to dismiss it. */
export interface StopResultSlotContext {
  readonly result: StopResult;
  readonly originName: string | null;
  /** The members as last read, to name the speakers of the result. */
  readonly members: readonly SessionMember[];
  readonly dismiss: () => void;
}

/**
 * The controls of the session view; the view decides where and when each is drawn:
 * - `stop` (ST-1 to ST-6, PB-14, PB-15): with the keys of the player, while the session is not
 *   ended; what it has to say is drawn in `noticeHost`.
 * - `stopResult` (ST-3, ST-4): above the ended banner, after `endAfterStop`, until dismissed.
 * - `masterVolume` (CV-1 to CV-7): the volume row, for a room or speaker-group session
 *   (`masterVolume` not null) while `lifecycle` is `starting` or `active`.
 * - `memberVolume`: in each member row, while `lifecycle` is `starting` or `active`. `isMain`:
 *   the one speaker of a session without a master, in the volume row.
 * - `pairing` (SP-17 to SP-19): inside the waiting panel of a Bluetooth source.
 * - `fileControls` (queue QU-1 to QU-6, QU-13): the player of a file (the song, its keys, the skipped
 *   notice), for a session with a `file` object while `starting` or `active`. A phone has its own player.
 * - `fileQueue` (QU-7 to QU-12): the queue, drawn by the file part in `queueHost` once it is read
 *   (the file part draws its loading and error states).
 */
export interface PlaybackSessionSlots {
  readonly stop?: (context: SessionSlotContext, noticeHost: HTMLElement | null) => ReactNode;
  readonly stopResult?: (context: StopResultSlotContext) => ReactNode;
  readonly masterVolume?: (context: SessionSlotContext) => ReactNode;
  readonly memberVolume?: (member: SessionMember, context: SessionSlotContext, isMain?: boolean) => ReactNode;
  readonly pairing?: (context: SessionSlotContext) => ReactNode;
  readonly fileControls?: (
    context: SessionSlotContext,
    fileQueue: ((context: FileQueueSlotContext) => ReactNode) | undefined,
    /** Where the queue region is drawn (below the stage pane); null until it mounts, undefined: inline. */
    queueHost?: HTMLElement | null,
  ) => ReactNode;
  readonly fileQueue?: (context: FileQueueSlotContext) => ReactNode;
}

/** The slots the routed page uses. C5.7, C5.8, C5.9 and C6.9 each fill their own entry here. */
export const SESSION_SLOTS: PlaybackSessionSlots = {
  fileControls: (context, fileQueue, queueHost) =>
    createElement(FileSession, { context, fileQueue, queueHost }),
  fileQueue: (context) =>
    createElement(FileQueue, { context, addFiles: createElement(FileAppend, { context }) }),
  masterVolume: (context) => createElement(SessionMasterVolume, { context }),
  memberVolume: (member, context, isMain = false) =>
    createElement(SessionMemberVolume, { key: member.speaker.id, member, context, isMain }),
  pairing: (context) => createElement(SessionPairing, { context }),
  stop: (context, noticeHost) => createElement(SessionStop, { context, noticeHost }),
  stopResult: (context) => createElement(SessionStopResult, context),
};
