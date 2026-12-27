import type { MemberStopResult, PlaybackSession } from '../api';
import { sameTarget, type MockPlayback, type PlaybackRefusal, type PlaybackTarget } from './playback';
import type { MockSpeaker } from './speakers';
import type { MockStore } from './store';
import type { MockAccount } from './world';

/** The place a member joined through, and when (a rising number). */
interface Joined {
  readonly place: PlaybackTarget;
  readonly order: number;
}

export type MockRemoval = { readonly refusal: PlaybackRefusal } | { readonly members: MemberStopResult[] };

const busy = (speakers: readonly MockSpeaker[], sessionIds?: readonly string[]): PlaybackRefusal => ({
  code: 'speaker_busy',
  message: 'A speaker is already playing in another session.',
  details: {
    speakerIds: speakers.map((speaker) => speaker.id),
    ...(sessionIds === undefined ? {} : { sessionIds: [...sessionIds] }),
  },
});

const notActive: PlaybackRefusal = { code: 'session_not_active', message: 'This playback has already ended.' };

/**
 * addPlaybackTarget and removePlaybackTarget of the mock (FR-PLAY-013, D-245) after the route's
 * lookup and rights. A change raises the incarnation of each session it touches once.
 */
export class MockTargets {
  /** Per session and speaker. A session without an entry has its members joined through its origin. */
  private readonly joined = new Map<string, Map<string, Joined>>();
  private order = 0;

  constructor(
    private readonly store: MockStore,
    private readonly playback: MockPlayback,
  ) {}

  drop(sessionId: string): void {
    this.joined.delete(sessionId);
  }

  add(
    account: MockAccount,
    session: PlaybackSession,
    target: PlaybackTarget,
    takeOver: boolean,
    /** `takeOverSessionIds`: the playbacks that may lose speakers; undefined: every one the caller may stop. */
    confirmed?: readonly string[],
  ): PlaybackRefusal | null {
    if (session.lifecycle !== 'active' || session.sourceStatus === 'source_error') {
      return notActive;
    }
    const ids = this.playback.requestedSpeakerIds(target);
    if (target.kind === 'speakerGroup' && ids.length === 0) {
      return { code: 'group_empty', message: 'This speaker group has no speakers.' };
    }
    const speakers = ids
      .map((id) => this.store.findSpeaker(id))
      .filter((speaker): speaker is MockSpeaker => speaker !== undefined);
    const present = new Set(session.members.map((member) => member.speaker.id));
    const missing = speakers.filter((speaker) => !present.has(speaker.id));
    if (speakers.length > 0 && missing.length === 0) {
      return null;
    }
    if (!speakers.some((speaker) => speaker.online)) {
      return target.kind === 'speaker'
        ? { code: 'speaker_offline', message: 'The speaker is offline.', details: { speakerIds: ids } }
        : { code: 'no_online_member', message: 'No speaker of the target is online.' };
    }
    const joining = missing.filter((speaker) => speaker.online);
    const skipped = missing
      .filter((speaker) => !speaker.online && !session.skippedSpeakerIds.includes(speaker.id))
      .map((speaker) => speaker.id);

    const taken = joining.flatMap((speaker) => {
      const from = this.playback.sessionOfSpeaker(speaker.id);
      return from === undefined ? [] : [{ speaker, from }];
    });
    const blocked = taken.filter(
      ({ from }) => !this.store.canUseTarget(account, from.origin) || from.lifecycle !== 'active',
    );
    if (blocked.length > 0) {
      return busy(blocked.map(({ speaker }) => speaker));
    }
    const losing = [...new Set(taken.map(({ from }) => from))];
    if (losing.some((from) => !takeOver || (confirmed !== undefined && !confirmed.includes(from.id)))) {
      return busy(taken.map(({ speaker }) => speaker), losing.map((from) => from.id));
    }
    if (joining.length === 0 && skipped.length === 0) {
      return null;
    }

    for (const from of losing) {
      this.takeFrom(from, new Set(taken.filter((t) => t.from === from).map((t) => t.speaker.id)));
    }
    const places = this.placesOf(session);
    if (joining.length > 0) {
      session.masterVolume ??= 100;
    }
    const added = new Set(joining.map((speaker) => speaker.id));
    for (const speaker of joining) {
      places.set(speaker.id, { place: target, order: ++this.order });
      session.members.push({
        speaker: { id: speaker.id, name: speaker.name, online: true },
        canSetVolume: true,
        status: 'starting',
        individualVolume: speaker.savedVolume,
        outputVolume: Math.round((speaker.savedVolume * (session.masterVolume ?? 100)) / 100),
      });
    }
    session.skippedSpeakerIds = [...session.skippedSpeakerIds.filter((id) => !added.has(id)), ...skipped];
    session.incarnation += 1;
    this.playback.emitChanged(session);
    this.playback.emitSpeakers([...added]);
    this.join(session, added);
    return null;
  }

  remove(session: PlaybackSession, target: PlaybackTarget): MockRemoval {
    if (session.lifecycle !== 'active' || session.sourceStatus === 'source_error') {
      return { refusal: notActive };
    }
    const ids = new Set(this.playback.requestedSpeakerIds(target));
    const leaving = new Set(session.members.map((m) => m.speaker.id).filter((id) => ids.has(id)));
    if (leaving.size === 0) {
      return { members: [] };
    }
    const capture = session.sourceSpeakerId;
    const staying =
      capture !== undefined && leaving.has(capture)
        ? [capture]
        : this.keepsOnline(session, leaving)
          ? undefined
          : [...leaving].filter((id) => this.store.findSpeaker(id)?.online === true);
    if (staying !== undefined) {
      return {
        refusal: {
          code: 'member_required',
          message: 'This cannot be taken out of the playback. Stop the playback instead.',
          details: { speakerIds: staying },
        },
      };
    }
    const members = this.playback.stopResultOf(session).members.filter((m) => leaving.has(m.speakerId));
    session.skippedSpeakerIds = session.skippedSpeakerIds.filter((id) => !ids.has(id));
    this.leave(session, leaving);
    return { members };
  }

  private keepsOnline(session: PlaybackSession, leaving: ReadonlySet<string>): boolean {
    return session.members.some(
      ({ speaker }) => !leaving.has(speaker.id) && this.store.findSpeaker(speaker.id)?.online === true,
    );
  }

  /** A takeover: the session ends without an online speaker or its capture speaker, else it goes on. */
  private takeFrom(session: PlaybackSession, leaving: ReadonlySet<string>): void {
    const capture = session.sourceSpeakerId;
    if (!this.keepsOnline(session, leaving) || (capture !== undefined && leaving.has(capture))) {
      session.members = session.members.filter((m) => !leaving.has(m.speaker.id));
      this.playback.endStopped(session);
      return;
    }
    this.leave(session, leaving);
  }

  private placesOf(session: PlaybackSession): Map<string, Joined> {
    let places = this.joined.get(session.id);
    if (places === undefined) {
      places = new Map(session.members.map((m) => [m.speaker.id, { place: session.origin, order: 0 }]));
      this.joined.set(session.id, places);
    }
    return places;
  }

  /** Speakers leave a session that goes on; the origin moves when nobody who joined through it remains. */
  private leave(session: PlaybackSession, leaving: ReadonlySet<string>): void {
    const places = this.placesOf(session);
    const former = session.origin;
    session.members = session.members.filter((member) => !leaving.has(member.speaker.id));
    for (const id of leaving) {
      places.delete(id);
    }
    const remaining = session.members.map((member) => {
      const id = member.speaker.id;
      return { id, ...(places.get(id) ?? { place: former, order: 0 }) };
    });
    const held = remaining.some(
      ({ id, place }) => sameTarget(place, former) || sameTarget(former, { kind: 'speaker', id }),
    );
    const eldest = [...remaining].sort((a, b) => a.order - b.order || a.id.localeCompare(b.id))[0];
    if (!held && eldest !== undefined) {
      const other = this.playback.sessionOfOrigin(eldest.place);
      const usable = this.playback.exists(eldest.place) && (other === undefined || other === session);
      session.origin = usable ? eldest.place : { kind: 'speaker', id: eldest.id };
    }
    const moved = !sameTarget(former, session.origin);
    if (moved) {
      Object.assign(session, { originName: (this.playback.targetName(session.origin) ?? '').slice(0, 200) });
    }
    session.incarnation += 1;
    this.playback.emitChanged(session, moved ? former : undefined);
    this.playback.emitSpeakers([...leaving, ...(moved ? remaining.map(({ id }) => id) : [])]);
  }

  /** The added speakers join after the answer (ADR 0126), after the scenario delay. */
  private join(session: PlaybackSession, added: ReadonlySet<string>): void {
    setTimeout(() => {
      if (this.playback.find(session.id) !== session || session.lifecycle !== 'active') {
        return;
      }
      const joined = session.members.filter((m) => added.has(m.speaker.id) && m.status === 'starting');
      if (joined.length === 0) {
        return;
      }
      for (const member of joined) {
        member.status = 'playing';
      }
      session.incarnation += 1;
      this.playback.emitChanged(session);
      this.playback.emitSpeakers(joined.map((member) => member.speaker.id));
    }, this.store.getState().delayMs);
  }
}
