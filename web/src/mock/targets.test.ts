import { describe, expect, it, vi } from 'vitest';
import type { PlaybackSession, Schemas } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import type { PlaybackTarget } from './playback';
import { MOCK_IDS } from './scenarios';
import { mockServerLifecycle } from '../test/mockApp';

// Anna: Use on rooms Kitchen, Patio and Study and on the Garden group, not on the Living room.
const { store } = mockServerLifecycle('speaker-groups', {
  beforeAll: () => prepareContractValidator(),
});

const BASE = 'http://localhost:3000/api/v1/playback/sessions';
const room = (id: string): PlaybackTarget => ({ kind: 'room', id });
const speaker = (id: string): PlaybackTarget => ({ kind: 'speaker', id });
const KITCHEN = room(MOCK_IDS.kitchenRoom);
const PATIO = room(MOCK_IDS.patioRoom);
const LIVING = room(MOCK_IDS.livingRoom);

interface Answer {
  error?: { code: string; details?: { speakerIds?: string[]; sessionIds?: string[] } };
}

async function send(operationId: 'addPlaybackTarget' | 'removePlaybackTarget', sessionId: string, body: object) {
  const path = operationId === 'addPlaybackTarget' ? 'targets' : 'targets/remove';
  const response = await fetch(`${BASE}/${sessionId}/${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  const answer = (await assertContractFetchResponse(operationId, response)) as unknown;
  return { status: response.status, answer: answer as Answer };
}

const add = (sessionId: string, target: PlaybackTarget, takeOver?: boolean) =>
  send('addPlaybackTarget', sessionId, { target, ...(takeOver === undefined ? {} : { takeOver }) });
const remove = (sessionId: string, target: PlaybackTarget) => send('removePlaybackTarget', sessionId, { target });

/** A running session on `origin` with the given speakers as members. */
function running(origin: PlaybackTarget, speakerIds: string[], sourceKind: 'file' | 'bluetooth' = 'file') {
  const speakers = speakerIds.map((id) => store.findSpeaker(id)!);
  return store.playback.create(origin, speakers, [], { startedBy: null, lifecycle: 'active', sourceKind });
}

const memberIds = (session: PlaybackSession) => session.members.map((member) => member.speaker.id);

describe('mock add and remove of playback targets', () => {
  // Verifies: FR-PLAY-013 (added speakers start, then play; the origin moves to the place that is left)
  it('adds a group to a speaker session and hands the session over when the first place leaves', async () => {
    store.playback.sessions.splice(0, store.playback.sessions.length);
    const session = running(speaker(MOCK_IDS.deckSpeaker), [MOCK_IDS.deckSpeaker]);
    const garden: PlaybackTarget = { kind: 'speakerGroup', id: MOCK_IDS.gardenSpeakerGroup };
    const added = await add(session.id, garden);
    expect(added.status).toBe(200);
    expect(added.answer).toMatchObject({
      incarnation: 2,
      masterVolume: 100,
      members: [{ status: 'playing' }, { speaker: { id: MOCK_IDS.atticLampSpeaker }, status: 'starting' }],
      skippedSpeakerIds: [MOCK_IDS.atticRadioSpeaker],
    });
    await vi.waitFor(() => expect(session.members.at(-1)?.status).toBe('playing'));
    const before = session.incarnation;

    const removed = await remove(session.id, speaker(MOCK_IDS.deckSpeaker));
    const answer = removed.answer as unknown as Schemas['RemovePlaybackTargetResult'];
    expect(answer.members).toEqual([{ speakerId: MOCK_IDS.deckSpeaker, result: 'confirmed' }]);
    expect(answer.session).toMatchObject({ origin: garden, originName: 'Garden', incarnation: before + 1 });

    await add(session.id, speaker(MOCK_IDS.deckSpeaker));
    const back = (await remove(session.id, garden)).answer as unknown as Schemas['RemovePlaybackTargetResult'];
    expect(back.session).toMatchObject({ origin: speaker(MOCK_IDS.deckSpeaker), skippedSpeakerIds: [] });
  });

  // Verifies: FR-PLAY-013 (rights and refusals change nothing)
  it.each([
    ['a place without Use', () => add(MOCK_IDS.kitchenSession, LIVING), 404, 'not_found'],
    ['a room without Use taken out', () => remove(MOCK_IDS.kitchenSession, LIVING), 404, 'not_found'],
    ['the only place taken out', () => remove(MOCK_IDS.kitchenSession, KITCHEN), 409, 'member_required'],
    ['a place that is not in', () => remove(MOCK_IDS.kitchenSession, PATIO), 200, undefined],
    ['a place that is in already', () => add(MOCK_IDS.kitchenSession, KITCHEN), 200, undefined],
  ])('answers %s', async (_name, request, status, code) => {
    const before = structuredClone(store.playback.sessions);
    const result = await request();
    expect([result.status, result.answer.error?.code]).toEqual([status, code]);
    expect(store.playback.sessions.map(memberIds)).toEqual(before.map(memberIds));
    expect(store.playback.sessions.map((s) => s.incarnation)).toEqual(before.map((s) => s.incarnation));
  });

  // Verifies: FR-PLAY-013 (the phone's speaker stays, although another one would play on)
  it('keeps the speaker that receives the phone', async () => {
    await add(MOCK_IDS.kitchenSession, PATIO);
    const result = await remove(MOCK_IDS.kitchenSession, KITCHEN);
    expect(result.answer.error).toMatchObject({
      code: 'member_required',
      details: { speakerIds: [MOCK_IDS.kitchenSpeaker] },
    });
  });

  // Verifies: FR-PLAY-013, FR-PLAY-005 (a takeover needs a confirmation and Use on the other origin)
  it.each([
    ['ends the other playback without a speaker left', PATIO, [MOCK_IDS.deckSpeaker], true, []],
    ['lets the other playback go on', PATIO, [MOCK_IDS.deckSpeaker, MOCK_IDS.atticLampSpeaker], true, [MOCK_IDS.atticLampSpeaker]],
    ['is refused without Use on the other origin', LIVING, [MOCK_IDS.deckSpeaker], false, [MOCK_IDS.deckSpeaker]],
  ])('%s', async (_name, otherOrigin, otherMembers, allowed, left) => {
    store.playback.sessions.splice(0, store.playback.sessions.length);
    const session = running(KITCHEN, [MOCK_IDS.kitchenSpeaker]);
    const other = running(otherOrigin, otherMembers);

    const unconfirmed = await add(session.id, speaker(MOCK_IDS.deckSpeaker));
    expect(unconfirmed.answer.error).toMatchObject({
      code: 'speaker_busy',
      details: { speakerIds: [MOCK_IDS.deckSpeaker] },
    });
    expect(unconfirmed.answer.error?.details?.sessionIds).toEqual(allowed ? [other.id] : undefined);

    const confirmed = await add(session.id, speaker(MOCK_IDS.deckSpeaker), true);
    expect(confirmed.status).toBe(allowed ? 200 : 409);
    const goesOn = store.playback.find(other.id);
    expect(goesOn === undefined ? [] : memberIds(goesOn)).toEqual(left);
  });
});
