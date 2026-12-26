import { describe, expect, it } from 'vitest';
import type { PlaybackSession, PlaybackSummary } from '../../../api';
import { KITCHEN_PLAYBACK_SESSION, PATIO_FILE_SESSION } from '../../../mock/scenarios';
import { EN } from '../../../test/englishText';
import { placeOffer } from './placeOffer';
import { playsIn, type Place } from './readPlaces';

const FILE = { queueRevision: 0, currentPosition: 0, currentFileName: 'a.mp3', itemCount: 1, repeatMode: 'off', shuffle: false } as const;
const patio: PlaybackSession = { ...PATIO_FILE_SESSION, file: FILE };
const [deck] = patio.members;

function place(change: Partial<Place> = {}): Place {
  return {
    kind: 'room',
    id: patio.origin.id,
    name: 'Patio',
    entity: undefined,
    playback: { state: 'idle' } as PlaybackSummary,
    speakers: [{ id: deck!.speaker.id, name: 'Deck', online: true }],
    isBusy: false,
    ...change,
  };
}

const other = (id: string): PlaybackSession => ({ ...patio, id, origin: { kind: 'speakerGroup', id }, originName: 'Downstairs' });
const speaker = (online: boolean) => [{ id: deck!.speaker.id, name: 'Deck', online }];
const QUIET = { id: 'quiet', name: 'Bench', online: true };

describe('placeOffer', () => {
  // Verifies: FR-APP-017, FR-APP-003, FR-PLAY-005
  it.each<[string, Place, PlaybackSession[], unknown]>([
    ['idle', place(), [KITCHEN_PLAYBACK_SESSION], { kind: 'play' }],
    ['playing with a queue', place(), [patio], { kind: 'ask', ending: [patio], appendTo: patio }],
    ['playing without a queue, whatever the source', place(), [{ ...patio, file: undefined }], { kind: 'ask', appendTo: null }],
    ['part of a larger playback', place(), [other('g')], { kind: 'ask', ending: [other('g')], appendTo: null }],
    ['a place whose speakers play in two', place(), [other('g'), other('h')], { kind: 'ask', ending: [{ id: 'g' }, { id: 'h' }], appendTo: null }],
    // The chip does not say that it plays; "Play now" still ends that music, so it is asked for and named.
    ['a room of which one speaker plays elsewhere', place({ speakers: [...speaker(true), QUIET] }), [other('g')], { kind: 'ask', ending: [other('g')], appendTo: null }],
    ['starting', place(), [{ ...patio, lifecycle: 'starting' }], { kind: 'blocked', reason: 'Patio is just starting.', ending: [] }],
    ['active before its playback is listed', place({ playback: { state: 'playing' } }), [], { kind: 'blocked', reason: 'Patio is just starting.' }],
    ['stopping', place(), [{ ...patio, lifecycle: 'stopping' }], { kind: 'blocked', reason: 'Patio is just stopping.', ending: [{ id: patio.id }] }],
    ['held by a hidden playback, also next to a visible one', place({ isBusy: true }), [patio], { kind: 'blocked', reason: 'Patio is in use.' }],
    ['offline', place({ speakers: speaker(false) }), [], { kind: 'blocked', reason: 'None of the speakers in Patio is online.' }],
    ['an offline single speaker', place({ kind: 'speaker', name: 'Deck', speakers: speaker(false) }), [], { kind: 'blocked', reason: 'Deck is offline.' }],
    ['without speakers', place({ speakers: [] }), [], { kind: 'blocked', reason: 'Patio has no speakers yet.' }],
  ])('%s', (_name, where, sessions, expected) => {
    expect(placeOffer(EN, where, sessions)).toMatchObject(expected as object);
  });

  // Verifies: FR-APP-017
  it.each<[string, Place, PlaybackSession, boolean]>([
    ['was started there', place({ speakers: [QUIET] }), patio, true],
    ['holds all of its speakers', place(), other('g'), true],
    ['holds all that are on', place({ speakers: [...speaker(true), { ...QUIET, online: false }] }), other('g'), true],
    ['holds one of two', place({ speakers: [...speaker(true), QUIET] }), other('g'), false],
    ['holds only one that is off', place({ speakers: speaker(false) }), other('g'), false],
    ['is somewhere else', place({ speakers: [QUIET] }), other('g'), false],
  ])('is the music of a place when it %s: %#', (_name, where, session, expected) => {
    expect(playsIn(session, where)).toBe(expected);
  });
});
