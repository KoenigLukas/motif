import { describe, expect, it } from 'vitest';
import type { PlaybackSession, SessionMember, Speaker, SpeakerRef, TargetKind } from '../../../api';
import type { Place, PlacesAndSpeakersRead } from '../../libraries/play';
import { playbackPlaces, takenPlaybacks, type PlaceRow } from './playbackPlaces';

const ref = (id: string, online = true): SpeakerRef => ({ id, name: id, online });
const member = (id: string, status: SessionMember['status'] = 'playing', online = true): SessionMember => ({
  speaker: ref(id, online),
  canSetVolume: true,
  status,
  individualVolume: 50,
  outputVolume: 50,
});
const playback = (id: string, members: SessionMember[], more: Partial<PlaybackSession> = {}): PlaybackSession => ({
  id,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'room', id: 'kitchen' },
  originName: 'Kitchen',
  source: { kind: 'file', displayName: 'Song' },
  lifecycle: 'active',
  sourceStatus: 'connected',
  members,
  skippedSpeakerIds: [],
  startedAt: '2026-12-24T10:00:00Z',
  ...more,
});

interface Lists {
  readonly rooms?: Record<string, SpeakerRef[]>;
  readonly groups?: Record<string, SpeakerRef[]>;
  readonly loose?: SpeakerRef[];
  /** Speakers a playback the user is not shown holds. */
  readonly hidden?: string[];
  /** Rooms and groups whose own playback state says such a playback holds a speaker of them. */
  readonly busy?: string[];
}

function lists({ rooms = {}, groups = {}, loose = [], hidden = [], busy = [] }: Lists): PlacesAndSpeakersRead {
  const places = (kind: TargetKind, entries: Record<string, SpeakerRef[]>) =>
    Object.entries(entries).map(([id, speakers]): Place => ({ kind, id, name: id, entity: undefined, playback: { state: busy.includes(id) ? 'busy' : 'idle' }, speakers, isBusy: false }));
  const refs = [...Object.values(rooms).flat(), ...loose];
  return {
    places: [...places('room', rooms), ...places('speakerGroup', groups)],
    roomNames: new Map(Object.entries(rooms).flatMap(([room, speakers]) => speakers.map(({ id }) => [id, room] as const))),
    speakers: refs.map(
      ({ id, name, online }) => ({ id, name, online, playback: { state: hidden.includes(id) ? 'busy' : 'idle' } }) as Speaker,
    ),
  };
}

/** A row on one line: key, state, then the action and why it does nothing. */
const line = ({ key, state, action, blocked }: PlaceRow) =>
  [
    key,
    state.kind === 'partly' ? `partly ${state.present}/${state.total}` : state.kind === 'unavailable' ? state.reason : state.kind,
    action,
    blocked,
  ]
    .filter(Boolean)
    .join(' ');

const home: Lists = { rooms: { kitchen: [ref('cooker')], office: [ref('desk'), ref('shelf')] }, groups: { party: [ref('desk'), ref('cooker')] } };
const phone = { sourceSpeakerId: 'cooker' };

describe('playbackPlaces', () => {
  // Verifies: FR-PLAY-013, FR-PLAY-007
  it.each([
    [
      'the last place',
      home,
      playback('here', [member('cooker')]),
      [],
      [
        'room:kitchen in remove lastPlace',
        'room:office out add',
        'speaker:desk out add',
        'speaker:shelf out add',
        'speakerGroup:party partly 1/2 add',
      ],
    ],
    [
      'the speaker of the phone, with a room and a group that share a speaker',
      home,
      playback('here', [member('cooker'), member('desk')], phone),
      [],
      [
        'room:kitchen in remove phoneSpeaker',
        'room:office partly 1/2 add',
        'speaker:desk in remove',
        'speaker:shelf out add',
        'speakerGroup:party in remove phoneSpeaker',
      ],
    ],
    [
      'joining and failed members, the failed one shown first',
      home,
      playback('here', [member('cooker'), member('desk', 'starting'), member('shelf', 'recovering')]),
      [],
      [
        'room:kitchen in remove',
        'room:office failed remove',
        'speaker:desk joining remove',
        'speaker:shelf failed remove',
        'speakerGroup:party joining remove',
      ],
    ],
    [
      'speakers another listed playback or a hidden one holds; an ending one is not counted',
      { ...home, loose: [ref('attic'), ref('cellar')], hidden: ['shelf'] },
      playback('here', [member('cooker')]),
      [playback('other', [member('desk'), member('attic')]), playback('over', [member('cellar')], { lifecycle: 'ending' })],
      [
        'room:kitchen in remove lastPlace',
        'room:office inUse',
        'speaker:desk elsewhere add',
        'speaker:shelf inUse',
        'speakerGroup:party partly 1/2 add',
        'speaker:attic elsewhere add',
        'speaker:cellar out add',
      ],
    ],
    [
      'a hidden playback holds only an offline speaker of the room',
      { rooms: { office: [ref('desk'), ref('shelf', false)] }, hidden: ['shelf'], busy: ['office'] },
      playback('here', [member('cooker')]),
      [],
      ['room:office out add', 'speaker:desk out add', 'speaker:shelf offline', 'speaker:cooker in remove lastPlace'],
    ],
    [
      'offline speakers, an empty group, and members the lists do not contain',
      { rooms: { kitchen: [ref('cooker'), ref('fridge', false)], cellar: [ref('barrel', false)] }, groups: { nobody: [] } },
      playback('here', [member('cooker'), member('guest')]),
      [],
      [
        'room:kitchen in remove',
        'speaker:cooker in remove',
        'speaker:fridge offline',
        'room:cellar noOnlineSpeaker',
        'speakerGroup:nobody emptyGroup',
        'speaker:guest in remove',
      ],
    ],
    [
      'a source that failed',
      { rooms: { kitchen: [ref('cooker')] } },
      playback('here', [member('cooker')], { sourceStatus: 'source_error' }),
      [],
      ['room:kitchen in'],
    ],
  ])('gives one row per place in a fixed order: %s', (_case, read, session, others, expected) => {
    expect(playbackPlaces(session, lists(read), [session, ...others]).map(line)).toEqual(expected);
  });

  // Verifies: FR-PLAY-013, FR-PLAY-005
  it('opens a room to its speakers unless it has only one, whose level its own row then shows', () => {
    const read = { ...home, rooms: { ...home.rooms, empty: [] } };
    const rows = playbackPlaces(playback('here', [member('cooker'), member('desk')]), lists(read), []);
    expect(rows.map(({ key, opens, room, member: shown }) => [key, opens, room, shown?.speaker.id ?? null])).toEqual([
      ['room:kitchen', false, null, 'cooker'],
      ['room:office', true, null, null],
      ['speaker:desk', false, 'room:office', 'desk'],
      ['speaker:shelf', false, 'room:office', null],
      ['room:empty', false, null, null],
      ['speakerGroup:party', false, null, null],
    ]);
  });

  // Verifies: FR-PLAY-013, FR-PLAY-005
  it('says of each named playback whether a takeover ends it', () => {
    const here = playback('here', [member('cooker')]);
    const read = lists({ rooms: { office: [ref('desk'), ref('shelf')], patio: [ref('deck'), ref('grill')] } });
    const sessions = [
      here,
      playback('goesOn', [member('desk'), member('deck'), member('porch', 'offline', false)]),
      playback('emptied', [member('shelf'), member('gone', 'offline', false)]),
      playback('phoneTaken', [member('shelf'), member('grill')], { sourceSpeakerId: 'shelf' }),
      playback('untouched', [member('grill')]),
    ];
    const asked = ['goesOn', 'emptied', 'phoneTaken', 'untouched', 'alreadyOver'];
    const taken = takenPlaybacks([ref('desk'), ref('shelf')], here, sessions, asked, read.roomNames);
    expect(taken.map((t) => [t.session.id, t.outcome === 'playsOn' ? t.places : t.outcome])).toEqual([
      ['goesOn', ['patio']],
      ['emptied', 'ends'],
      ['phoneTaken', 'ends'],
    ]);
  });
});
