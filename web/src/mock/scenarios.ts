import type {
  ErrorCode,
  ErrorDetails,
  Me,
  PendingSpeaker,
  PlaybackSession,
  Schemas,
} from '../api';
import type { StreamOpenFault } from './events';
import type { MockQueueSeed } from './fileSessions';
import type { SeedGrants, SeedRoom, SeedSpeakerGroup, SeedUserGroup } from './permissions';
import type { MockWorldSeed, SeedAccount, SeedAuthSession, SeedInvitation } from './world';
import { LIBRARY_IDS, LIBRARY_RIGHTS_SEEDS, LIBRARY_SEEDS, type MockLibrarySeed } from './libraryFixtures';
import type { MockRoomPlanSeed } from './roomPlans';
import type { MockSpeakerSeed } from './speakers';
import type { MockSpotifySeed } from './spotify';

export const MOCK_SCENARIO_NAMES = [
  'user',
  'admin',
  'signed-out',
  'not-ready',
  'access-expired',
  'refresh-fails',
  'multi-session',
  'waiting-bluetooth',
  'empty',
  'admin-empty',
  'network-error',
  'offline-signout',
  'forbidden',
  'database-unavailable',
  'slow-load',
  // C1 accounts scenarios (CD1 states)
  'profile-rights',
  'two-sessions',
  'many-sessions',
  'many-sessions-signed-out',
  'two-admins',
  'invitations',
  'admin-user-rights',
  'throttled',
  'many-users',
  // C2 live-update scenarios (CD2 section 8)
  'live',
  'live-admin',
  'stream-drop',
  'stream-expired',
  // C3 speaker scenarios (CD3; documented above SPEAKER_SEEDS)
  'speakers',
  'speakers-manage',
  'speakers-admin',
  // C3.2 adoption scenarios (documented above PENDING_PRESETS)
  'pending-several',
  // C4.3 room scenarios (documented above ROOM_PRESETS)
  'rooms',
  'rooms-manage',
  'rooms-admin',
  'rooms-admin-empty',
  // Floors of the house (documented above the 'floors' preset)
  'floors',
  // Spotify experiment scenarios (documented above SPOTIFY_SEED)
  'spotify',
  'spotify-key',
  // C4.12 room-plan scenarios (documented above ROOM_PLAN_PRESETS)
  'room-plan',
  'room-plan-none',
  // C4.4 speaker-group scenarios (documented above GROUP_PRESETS)
  'speaker-groups',
  'speaker-groups-admin',
  // C4.11 user-group scenarios (documented above USER_GROUP_PRESETS)
  'user-groups',
  'user-groups-admin',
  // C5.1 playback scenarios (documented above PLAYBACK_GROUP_SEEDS)
  'playback',
  'playback-several',
  'playback-bluetooth',
  'playback-cover',
  // C6.1 library scenarios (documented above LIBRARY_PRESETS)
  'libraries',
  'libraries-user',
  'libraries-empty',
  // FEAT-021.7 library rights (documented above LIBRARY_PRESETS)
  'libraries-rights',
  'libraries-grant-use',
  // C6.2 (file sessions and queues)
  'queue',
  'queue-paused',
  'queue-last-item',
  'queue-origin-only',
  'queue-covers',
] as const;

export type MockScenarioName = (typeof MOCK_SCENARIO_NAMES)[number];

export type MockAuthState = 'authenticated' | 'access_expired' | 'unauthenticated';
export type MockRefreshBehavior = 'succeed' | 'fail_unauthenticated';
export type MockLogoutBehavior = 'succeed' | 'network_error';

export type MockFaultSpec =
  | { readonly kind: 'network'; readonly once?: boolean }
  | {
      readonly kind: 'error';
      readonly code: ErrorCode;
      readonly message?: string;
      readonly details?: ErrorDetails;
      readonly headers?: Readonly<Record<string, string>>;
      readonly once?: boolean;
    };

export interface MockScenarioConfig {
  readonly ready: boolean;
  readonly authState: MockAuthState;
  readonly currentUser: Me;
  readonly refreshBehavior: MockRefreshBehavior;
  readonly logoutBehavior: MockLogoutBehavior;
  readonly playbackSessions: readonly PlaybackSession[];
  readonly pendingSpeakers: readonly PendingSpeaker[];
  readonly serverControlFingerprint: string;
  readonly faults: Readonly<Record<string, MockFaultSpec>>;
  readonly delayMs: number;
  /** Accounts, sign-in sessions, invitations and throttling behind the C1 operations. */
  readonly world: MockWorldSeed;
  /** Answers of the next stream opens, queued at load (marked faults of `GET /events`). */
  readonly streamOpenFaults?: readonly StreamOpenFault[];
  /** Adopted speakers (C3); none when omitted. */
  readonly speakers?: readonly MockSpeakerSeed[];
  /** Pairing codes the nodes of pending speakers show, by speaker ID (C3.2); none when omitted. */
  readonly pairingCodes?: Readonly<Record<string, string>>;
  /** The floors of the house, the lowest first (D-288); none when omitted. */
  readonly floors?: readonly Schemas['Floor'][];
  /** Room plans with their placed speakers (C4.12); none when omitted. */
  readonly roomPlans?: readonly MockRoomPlanSeed[];
  /** Audio libraries with their file trees (C6.1); none when omitted. */
  readonly libraries?: readonly MockLibrarySeed[];
  /** The queues of the seeded file sessions (C6.2), resolved against `libraries`; none when omitted. */
  readonly fileQueues?: readonly MockQueueSeed[];
  /** A start connects a phone the starter has on the capture speaker by itself (FR-AUDIO-024). */
  readonly connectsRememberedPhones?: boolean;
  /** The Spotify experiment (FR-AUDIO-004); off when omitted. */
  readonly spotify?: MockSpotifySeed;
}

type ScenarioPreset = Omit<MockScenarioConfig, 'world'> & { readonly world?: MockWorldSeed };

const SCENARIO_SET: ReadonlySet<string> = new Set(MOCK_SCENARIO_NAMES);

/** Returns true when value is a recognized seed scenario name. */
export function isMockScenarioName(value: unknown): value is MockScenarioName {
  return typeof value === 'string' && SCENARIO_SET.has(value);
}

export const MOCK_IDS = {
  annaUser: '0193a5f2-7c1e-7000-8000-000000000001',
  annaPhone: '0193a5f2-7c1e-7000-8000-000000000b01',
  annaProgram: '0193a5f2-7c1e-7000-8000-000000000c01',
  annaUnnamedPhone: '0193a5f2-7c1e-7000-8000-000000000b02',
  lenaUser: '0193a5f2-7c1e-7000-8000-000000000002',
  defaultUserGroup: '0193a5f2-7c1e-7000-8000-000000000101',
  kidsUserGroup: '0193a5f2-7c1e-7000-8000-000000000102',
  guestsUserGroup: '0193a5f2-7c1e-7000-8000-000000000103',
  kitchenRoom: '0193a5f2-7c1e-7000-8000-000000000201',
  livingRoom: '0193a5f2-7c1e-7000-8000-000000000202',
  kitchenSpeaker: '0193a5f2-7c1e-7000-8000-000000000301',
  livingRoomLeftSpeaker: '0193a5f2-7c1e-7000-8000-000000000302',
  livingRoomRightSpeaker: '0193a5f2-7c1e-7000-8000-000000000303',
  pendingKitchen: '0193a5f2-7c1e-7000-8000-000000000401',
  pendingPatio: '0193a5f2-7c1e-7000-8000-000000000402',
  kitchenSession: '0193a5f2-7c1e-7000-8000-000000000501',
  livingRoomSession: '0193a5f2-7c1e-7000-8000-000000000502',
  deckSession: '0193a5f2-7c1e-7000-8000-000000000503',
  bertUser: '0193a5f2-7c1e-7000-8000-000000000003',
  deletedUser: '0193a5f2-7c1e-7000-8000-000000000004',
  deckSpeaker: '0193a5f2-7c1e-7000-8000-000000000304',
  patioRoom: '0193a5f2-7c1e-7000-8000-000000000203',
  studyRoom: '0193a5f2-7c1e-7000-8000-000000000204',
  atticRoom: '0193a5f2-7c1e-7000-8000-000000000205',
  atticLampSpeaker: '0193a5f2-7c1e-7000-8000-000000000305',
  atticRadioSpeaker: '0193a5f2-7c1e-7000-8000-000000000306',
  eveningSpeakerGroup: '0193a5f2-7c1e-7000-8000-000000000701',
  partySpeakerGroup: '0193a5f2-7c1e-7000-8000-000000000702',
  weekendSpeakerGroup: '0193a5f2-7c1e-7000-8000-000000000703',
  gardenSpeakerGroup: '0193a5f2-7c1e-7000-8000-000000000704',
  gardenSession: '0193a5f2-7c1e-7000-8000-000000000504',
  kitchenCover: '0193a5f2-7c1e-7000-8000-000000000a01',
  deckSpotifySession: '0193a5f2-7c1e-7000-8000-000000000506',
  atticSpotifySession: '0193a5f2-7c1e-7000-8000-000000000507',
  livingRoomRightSpotifySession: '0193a5f2-7c1e-7000-8000-000000000508',
  deckSpotifyCover: '0193a5f2-7c1e-7000-8000-000000000a11',
  atticSpotifyCover: '0193a5f2-7c1e-7000-8000-000000000a12',
  patioFileSession: '0193a5f2-7c1e-7000-8000-000000000505',
  quietSpeakerGroup: '0193a5f2-7c1e-7000-8000-000000000705',
  annaCurrentAuthSession: '0193a5f2-7c1e-7000-8000-000000000801',
  annaPhoneAuthSession: '0193a5f2-7c1e-7000-8000-000000000802',
  annaUnknownAuthSession: '0193a5f2-7c1e-7000-8000-000000000803',
  annaTabletAuthSession: '0193a5f2-7c1e-7000-8000-000000000804',
  annaDesktopAuthSession: '0193a5f2-7c1e-7000-8000-000000000805',
  validInvitation: '0193a5f2-7c1e-7000-8000-000000000901',
  expiredInvitation: '0193a5f2-7c1e-7000-8000-000000000902',
  revokedInvitation: '0193a5f2-7c1e-7000-8000-000000000903',
  redeemedInvitation: '0193a5f2-7c1e-7000-8000-000000000904',
  redeemedDeletedUserInvitation: '0193a5f2-7c1e-7000-8000-000000000905',
  deletedIssuerInvitation: '0193a5f2-7c1e-7000-8000-000000000906',
  ...LIBRARY_IDS,
} as const;

/** Obviously fake sign-in passwords of the strict (C1) seed accounts. Mock data only. */
export const MOCK_TEST_PASSWORDS = {
  anna: 'anna-test-pass-1',
  bert: 'bert-test-pass-1',
  lena: 'lena-test-pass-1',
} as const;

/** Reset codes of the seed accounts, in the format of the CD1 wireframes. Mock data only. */
export const MOCK_RESET_CODES = {
  anna: 'K7MP-4W9X-2QRN-8VBT',
  bert: 'B3RT-5NCD-7XQM-2HJK',
  lena: 'H9NA-6PWE-3TSR-4VGF',
} as const;

/** Link tokens of the seeded invitations (43 or 44 characters). Mock data only. */
export const MOCK_INVITATION_TOKENS = {
  valid: 'mock-valid-invitation-token-0000000000000001',
  expired: 'mock-expired-invitation-token-00000000000002',
  revoked: 'mock-revoked-invitation-token-00000000000003',
  redeemed: 'mock-redeemed-invitation-token-0000000000004',
  redeemedDeletedUser: 'mock-redeemed-deleted-invitation-token-00005',
  deletedIssuer: 'mock-deleted-issuer-invitation-token-000006',
} as const;

export const SERVER_CONTROL_FINGERPRINT =
  'sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08';

export const ANNA_USER: Me = {
  id: MOCK_IDS.annaUser,
  username: 'Anna',
  avatar: null,
  isAdmin: false,
  createdAt: '2026-11-19T10:00:00Z',
  sessionCount: 1,
};

export const LENA_ADMIN: Me = {
  id: MOCK_IDS.lenaUser,
  username: 'Lena',
  avatar: null,
  isAdmin: true,
  createdAt: '2026-11-19T09:00:00Z',
  userGroups: [{ id: MOCK_IDS.defaultUserGroup, name: 'Default' }],
  sessionCount: 1,
};

export const KITCHEN_PLAYBACK_SESSION: PlaybackSession = {
  id: MOCK_IDS.kitchenSession,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'room', id: MOCK_IDS.kitchenRoom },
  originName: 'Kitchen',
  source: { kind: 'bluetooth', displayName: "Anna's phone" },
  sourceSpeakerId: MOCK_IDS.kitchenSpeaker,
  lifecycle: 'active',
  sourceStatus: 'connected',
  sourceDeadlineAt: null,
  masterVolume: 55,
  members: [
    {
      speaker: {
        id: MOCK_IDS.kitchenSpeaker,
        name: 'Kitchen',
        online: true,
      },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 80,
      outputVolume: 44,
    },
  ],
  skippedSpeakerIds: [],
  startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' },
  startedAt: '2026-11-19T12:00:00Z',
};

export const LIVING_ROOM_PLAYBACK_SESSION: PlaybackSession = {
  id: MOCK_IDS.livingRoomSession,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'room', id: MOCK_IDS.livingRoom },
  originName: 'Living room',
  source: { kind: 'bluetooth', displayName: "Lena's tablet" },
  sourceSpeakerId: MOCK_IDS.livingRoomLeftSpeaker,
  lifecycle: 'active',
  sourceStatus: 'connected',
  sourceDeadlineAt: null,
  masterVolume: 60,
  members: [
    {
      speaker: {
        id: MOCK_IDS.livingRoomLeftSpeaker,
        name: 'Living room left',
        online: true,
      },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 100,
      outputVolume: 60,
    },
    {
      speaker: {
        id: MOCK_IDS.livingRoomRightSpeaker,
        name: 'Living room right',
        online: true,
      },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 100,
      outputVolume: 60,
    },
  ],
  skippedSpeakerIds: [],
  startedBy: { id: MOCK_IDS.lenaUser, username: 'Lena' },
  startedAt: '2026-11-19T12:15:00Z',
};

/**
 * The seeded pairing codes expire relative to the time the module loads (the mock clock starts
 * there), so the page does not show them as expired (Hallway stays expired).
 */
const LOAD_MS = Date.now();
const inMinutes = (minutes: number): string =>
  new Date(LOAD_MS + minutes * 60_000).toISOString().split('.')[0] + 'Z';

export const SEED_PENDING_SPEAKERS: readonly PendingSpeaker[] = [
  {
    id: MOCK_IDS.pendingKitchen,
    placeholderName: 'pi-kitchen',
    nodeIdentity: 'sha256:4e07408562bedb8b60ce05c1decfe3ad16b72230967de01f640b7e4729b49fce',
    address: '192.168.1.41',
    firstSeenAt: '2026-11-19T11:30:00Z',
    pairingCodeExpiresAt: inMinutes(8),
  },
  {
    id: MOCK_IDS.pendingPatio,
    placeholderName: 'pi-patio',
    nodeIdentity: 'sha256:ef2d127de37b942baad06145e54b0c619a1f22327b2ebbcfbec78f5564afe39d',
    address: '192.168.1.42',
    firstSeenAt: '2026-11-19T11:35:00Z',
    pairingCodeExpiresAt: inMinutes(9),
  },
];

/** The codes the nodes of the seeded pending speakers show (never in `listPendingSpeakers`). */
export const SEED_PAIRING_CODES: Readonly<Record<string, string>> = {
  [MOCK_IDS.pendingKitchen]: '7KQ2-M9XD',
  [MOCK_IDS.pendingPatio]: 'B4TN-5RHW',
};

export const DEFAULT_SLOW_LOAD_DELAY_MS = 12_000;

type AccountsScenarioName =
  | 'profile-rights'
  | 'two-sessions'
  | 'many-sessions'
  | 'many-sessions-signed-out'
  | 'two-admins'
  | 'invitations'
  | 'admin-user-rights'
  | 'throttled'
  | 'many-users';

type LiveScenarioName = 'live' | 'live-admin' | 'stream-drop' | 'stream-expired';

type SpeakerScenarioName = 'speakers' | 'speakers-manage' | 'speakers-admin';

type PendingScenarioName = 'pending-several';

type RoomScenarioName = 'rooms' | 'rooms-manage' | 'rooms-admin' | 'rooms-admin-empty' | 'spotify' | 'spotify-key';

type RoomPlanScenarioName = 'room-plan' | 'room-plan-none';

type GroupScenarioName = 'speaker-groups' | 'speaker-groups-admin';

type UserGroupScenarioName = 'user-groups' | 'user-groups-admin';

type PlaybackScenarioName = 'playback' | 'playback-several' | 'playback-bluetooth' | 'playback-cover';

type LibraryScenarioName =
  | 'libraries'
  | 'libraries-user'
  | 'libraries-empty'
  | 'libraries-rights'
  | 'libraries-grant-use';

type QueueScenarioName = 'floors' | 'queue' | 'queue-paused' | 'queue-last-item' | 'queue-origin-only' | 'queue-covers';

const BASE_PRESETS: Record<
  Exclude<
    MockScenarioName,
    | AccountsScenarioName
    | LiveScenarioName
    | SpeakerScenarioName
    | PendingScenarioName
    | RoomScenarioName
    | RoomPlanScenarioName
    | GroupScenarioName
    | UserGroupScenarioName
    | PlaybackScenarioName
    | LibraryScenarioName
    | QueueScenarioName
  >,
  ScenarioPreset
> = {
  user: {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  admin: {
    ready: true,
    authState: 'authenticated',
    currentUser: LENA_ADMIN,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION, LIVING_ROOM_PLAYBACK_SESSION],
    pendingSpeakers: SEED_PENDING_SPEAKERS,
    pairingCodes: SEED_PAIRING_CODES,
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'signed-out': {
    ready: true,
    authState: 'unauthenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'not-ready': {
    ready: false,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'access-expired': {
    ready: true,
    authState: 'access_expired',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'refresh-fails': {
    ready: true,
    authState: 'access_expired',
    currentUser: ANNA_USER,
    refreshBehavior: 'fail_unauthenticated',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'multi-session': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION, LIVING_ROOM_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'waiting-bluetooth': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [
      {
        ...KITCHEN_PLAYBACK_SESSION,
        sourceStatus: 'waiting',
        sourceDeadlineAt: '2026-11-19T12:02:00Z',
        // The members hold authority already: they play while the phone is awaited (A5.9).
        members: KITCHEN_PLAYBACK_SESSION.members,
      },
    ],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  empty: {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'admin-empty': {
    ready: true,
    authState: 'authenticated',
    currentUser: LENA_ADMIN,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'network-error': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {
      '/playback/sessions': { kind: 'network' },
    },
    delayMs: 0,
  },
  'offline-signout': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'network_error',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  forbidden: {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: 0,
  },
  'database-unavailable': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {
      '*': {
        kind: 'error',
        code: 'database_unavailable',
        message: 'The database is temporarily unreachable.',
        details: { retryAfterSeconds: 5 },
        headers: { 'Retry-After': '5' },
      },
    },
    delayMs: 0,
  },
  'slow-load': {
    ready: true,
    authState: 'authenticated',
    currentUser: ANNA_USER,
    refreshBehavior: 'succeed',
    logoutBehavior: 'succeed',
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    faults: {},
    delayMs: DEFAULT_SLOW_LOAD_DELAY_MS,
  },
};

/* --------------------------------- accounts world --------------------------------- */

const DEFAULT_USER_GROUP = { id: MOCK_IDS.defaultUserGroup, name: 'Default' } as const;

const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

interface WorldOptions {
  /** Real passwords for Anna and Lena (C1 scenarios). Legacy scenarios accept any password. */
  readonly strict?: boolean;
  /** Extra standard users with 40-character names, for long lists (many-users). */
  readonly extraUsers?: number;
  readonly adminIds?: readonly string[];
  readonly sessions?: readonly SeedAuthSession[];
  readonly phones?: MockWorldSeed['phones'];
  readonly deviceTokens?: MockWorldSeed['deviceTokens'];
  readonly invitations?: readonly SeedInvitation[];
  readonly throttles?: MockWorldSeed['throttles'];
  /** Direct grants per user ID (C4.1); users without an entry have none. */
  readonly directGrants?: Readonly<Record<string, SeedGrants>>;
  /** Grants of the default user group, which every account is in; none when omitted. */
  readonly defaultGroupGrants?: SeedGrants;
  /** The rooms of the world (C4.3); Kitchen, Living room and Patio when omitted. */
  readonly rooms?: readonly SeedRoom[];
  /** The speaker groups of the world (C4.4); only Evening, without members, when omitted. */
  readonly speakerGroups?: readonly SeedSpeakerGroup[];
  /** User groups besides the default one (C4.11), with their member user IDs; none when omitted. */
  readonly userGroups?: readonly (SeedUserGroup & { readonly memberIds: readonly string[] })[];
}

function seedAccounts(options: WorldOptions): SeedAccount[] {
  const strict = options.strict === true;
  const admins = new Set(options.adminIds ?? [MOCK_IDS.lenaUser]);
  const all: SeedAccount[] = [
    {
      id: MOCK_IDS.annaUser,
      username: 'Anna',
      password: strict ? MOCK_TEST_PASSWORDS.anna : null,
      resetCode: MOCK_RESET_CODES.anna,
      avatar: null,
      isAdmin: admins.has(MOCK_IDS.annaUser),
      createdAt: ANNA_USER.createdAt,
      userGroups: [DEFAULT_USER_GROUP],
    },
    {
      id: MOCK_IDS.bertUser,
      username: 'Bert',
      password: MOCK_TEST_PASSWORDS.bert,
      resetCode: MOCK_RESET_CODES.bert,
      avatar: null,
      isAdmin: admins.has(MOCK_IDS.bertUser),
      createdAt: '2026-11-19T10:30:00Z',
      userGroups: [DEFAULT_USER_GROUP],
    },
    {
      id: MOCK_IDS.lenaUser,
      username: 'Lena',
      password: strict ? MOCK_TEST_PASSWORDS.lena : null,
      resetCode: MOCK_RESET_CODES.lena,
      avatar: null,
      isAdmin: admins.has(MOCK_IDS.lenaUser),
      createdAt: LENA_ADMIN.createdAt,
      userGroups: [DEFAULT_USER_GROUP],
    },
  ];
  const extra: SeedAccount[] = Array.from({ length: options.extraUsers ?? 0 }, (_, index) => {
    const n = String(index + 1).padStart(2, '0');
    return {
      id: `0193a5f2-7c1e-7000-8000-0000000100${n}`,
      username: `user-${n}-with-a-very-long-run-unique-name`.slice(0, 40).padEnd(40, 'x'),
      password: MOCK_TEST_PASSWORDS.bert,
      resetCode: MOCK_RESET_CODES.bert,
      avatar: null,
      isAdmin: false,
      createdAt: '2026-11-19T10:30:00Z',
      userGroups: [DEFAULT_USER_GROUP],
    };
  });
  return [...all, ...extra];
}

function buildWorld(options: WorldOptions = {}): MockWorldSeed {
  const extraGroups = options.userGroups ?? [];
  // Memberships come from the accounts' `userGroups` refs.
  const accounts = seedAccounts(options).map((account) => ({
    ...account,
    userGroups: [
      ...account.userGroups,
      ...extraGroups
        .filter((group) => group.memberIds.includes(account.id))
        .map((group) => ({ id: group.id, name: group.name })),
    ],
  }));
  return {
    accounts,
    sessions: options.sessions ?? [],
    phones: options.phones ?? [],
    deviceTokens: options.deviceTokens ?? [],
    invitations: options.invitations ?? [],
    throttles: options.throttles ?? [],
    // The rooms and the speaker group exist in every scenario; speakers come from the scenario's
    // `speakers` (a room's members are the speakers whose roomId names it). Evening has no members.
    permissions: {
      rooms: options.rooms ?? [
        { id: MOCK_IDS.kitchenRoom, name: 'Kitchen' },
        { id: MOCK_IDS.livingRoom, name: 'Living room' },
        { id: MOCK_IDS.patioRoom, name: 'Patio' },
      ],
      speakerGroups: options.speakerGroups ?? [{ id: MOCK_IDS.eveningSpeakerGroup, name: 'Evening' }],
      userGroups: [
        {
          ...DEFAULT_USER_GROUP,
          isDefault: true,
          ...(options.defaultGroupGrants ? { grants: options.defaultGroupGrants } : {}),
        } satisfies SeedUserGroup,
        ...extraGroups.map(({ id, name, grants }) => ({ id, name, ...(grants ? { grants } : {}) })),
      ],
      directGrants: options.directGrants ?? {},
    },
  };
}

/**
 * The grants of the C0 scenarios and the C2 live scenarios: a standard user gets Use on the origin
 * of each seeded session, so `listPlaybackSessions` (only sessions whose origin the caller can use,
 * FR-PLAY-007, C5.1) still lists them; scenarios without sessions keep a user without grants.
 */
function sessionOriginGrants(
  user: Me,
  sessions: readonly PlaybackSession[],
): Readonly<Record<string, SeedGrants>> {
  if (user.isAdmin || sessions.length === 0) {
    return {};
  }
  const of = (kind: PlaybackSession['origin']['kind']) =>
    [...new Set(sessions.filter((s) => s.origin.kind === kind).map((s) => s.origin.id))].map((itemId) => ({
      itemId,
      manage: false,
    }));
  return { [user.id]: { speakers: of('speaker'), rooms: of('room'), speakerGroups: of('speakerGroup') } };
}

/** Anna's sessions as in the profile-sessions wireframe; the first is the browser's own. */
const ANNA_DEVICE_SESSIONS: readonly SeedAuthSession[] = [
  {
    id: MOCK_IDS.annaCurrentAuthSession,
    userId: MOCK_IDS.annaUser,
    deviceLabel: 'Laptop — Firefox on Linux',
    createdAgoMs: 2 * DAY_MS,
    refreshedAgoMs: MINUTE_MS,
    current: true,
  },
  {
    id: MOCK_IDS.annaPhoneAuthSession,
    userId: MOCK_IDS.annaUser,
    deviceLabel: 'Phone — Safari on iOS',
    createdAgoMs: 5 * DAY_MS,
    refreshedAgoMs: 3 * HOUR_MS,
  },
  {
    id: MOCK_IDS.annaUnknownAuthSession,
    userId: MOCK_IDS.annaUser,
    deviceLabel: null,
    createdAgoMs: 6 * DAY_MS,
    refreshedAgoMs: DAY_MS,
  },
  {
    id: MOCK_IDS.annaTabletAuthSession,
    userId: MOCK_IDS.annaUser,
    deviceLabel: 'Tablet — Chrome on Android',
    createdAgoMs: 9 * DAY_MS,
    refreshedAgoMs: 3 * DAY_MS,
  },
  {
    id: MOCK_IDS.annaDesktopAuthSession,
    userId: MOCK_IDS.annaUser,
    deviceLabel: 'Desktop — Edge on Windows',
    createdAgoMs: 20 * DAY_MS,
    refreshedAgoMs: 10 * DAY_MS,
  },
];

const SPEAKER_OUTPUTS = [
  { id: 'analog', label: 'Analog (headphone jack)' },
  { id: 'hdmi', label: 'HDMI' },
] as const;

export const SPEAKER_SEEDS: readonly MockSpeakerSeed[] = [
  {
    id: MOCK_IDS.kitchenSpeaker,
    name: 'Kitchen',
    description: 'Above the stove',
    roomId: MOCK_IDS.kitchenRoom,
    online: true,
    lastHeartbeatAt: '2026-11-21T09:59:50Z',
    savedVolume: 40,
    outputs: SPEAKER_OUTPUTS,
    selectedOutputId: 'analog',
    logs: [
      { receivedAt: '2026-11-21T09:00:01Z', level: 'info', text: 'node started, version 2.0.0' },
      { receivedAt: '2026-11-21T09:00:05Z', level: 'debug', text: 'heartbeat acknowledged' },
      { receivedAt: '2026-11-21T09:30:12Z', level: 'warning', text: 'output <b>analog</b> underrun (3 frames)' },
      { receivedAt: '2026-11-21T09:45:40Z', level: 'error', text: 'could not read /sys/class/thermal: permission denied' },
    ],
  },
  {
    id: MOCK_IDS.livingRoomLeftSpeaker,
    name: 'Living room left',
    description: null,
    roomId: null,
    online: false,
    lastHeartbeatAt: '2026-11-21T08:12:00Z',
    savedVolume: 55,
    outputs: [SPEAKER_OUTPUTS[0]],
    selectedOutputId: 'analog',
    logs: [
      { receivedAt: '2026-11-21T08:10:00Z', level: 'info', text: 'node started, version 2.0.0' },
      { receivedAt: '2026-11-21T08:11:58Z', level: 'warning', text: 'network link lost, retrying' },
    ],
  },
  {
    id: MOCK_IDS.livingRoomRightSpeaker,
    name: 'Living room right',
    description: 'Next to the bookshelf',
    roomId: MOCK_IDS.livingRoom,
    online: true,
    lastHeartbeatAt: '2026-11-21T09:59:48Z',
    savedVolume: 55,
    outputs: SPEAKER_OUTPUTS,
    selectedOutputId: 'hdmi',
    logs: null,
  },
  {
    id: MOCK_IDS.deckSpeaker,
    name: 'Deck',
    description: 'Outdoor speaker',
    roomId: MOCK_IDS.patioRoom,
    online: true,
    lastHeartbeatAt: '2026-11-21T09:59:55Z',
    identityConflict: { at: '2026-11-21T09:40:00Z', address: '192.168.1.57' },
    savedVolume: 65,
    outputs: [...SPEAKER_OUTPUTS, { id: 'usb-dac', label: 'USB DAC' }],
    selectedOutputId: 'usb-dac',
    logs: [{ receivedAt: '2026-11-21T09:50:00Z', level: 'info', text: 'session started' }],
  },
];

/**
 * The mixed rights of `profile-rights` (Anna) and `admin-user-rights` (Bert): Use and Manage on the
 * Kitchen speaker (direct), Use and Manage on the Patio room (direct), so Use on Deck through room
 * Patio (FR-PERM-007, FR-APP-011: room Manage gives Use, not Manage, on its speakers), and Use on
 * the Evening speaker group through the default user group, which every account is in. Before C4.1
 * the seed showed Manage on Deck through the room, which A4 does not give; Manage moved to Kitchen
 * so the shown counts stay the same.
 */
const MIXED_DIRECT_GRANTS: SeedGrants = {
  speakers: [{ itemId: MOCK_IDS.kitchenSpeaker, manage: true }],
  rooms: [{ itemId: MOCK_IDS.patioRoom, manage: true }],
};
const MIXED_DEFAULT_GROUP_GRANTS: SeedGrants = {
  speakerGroups: [{ itemId: MOCK_IDS.eveningSpeakerGroup, manage: false }],
};

/** Anna's remembered phones (FR-AUDIO-024): one on the Kitchen speaker, one without a name on a speaker she may not see. */
const ANNA_PHONES: NonNullable<MockWorldSeed['phones']> = [
  {
    id: MOCK_IDS.annaPhone,
    userId: MOCK_IDS.annaUser,
    speakerId: MOCK_IDS.kitchenSpeaker,
    name: "Anna's iPhone",
    pairedAgoMs: 9 * DAY_MS,
    usedAgoMs: HOUR_MS,
  },
  {
    id: MOCK_IDS.annaUnnamedPhone,
    userId: MOCK_IDS.annaUser,
    speakerId: MOCK_IDS.livingRoomLeftSpeaker,
    name: null,
    pairedAgoMs: 30 * DAY_MS,
    usedAgoMs: 3 * DAY_MS,
  },
];

/** The program connected to Anna's account (FR-AUTH-017). */
const ANNA_PROGRAMS: NonNullable<MockWorldSeed['deviceTokens']> = [
  {
    id: MOCK_IDS.annaProgram,
    userId: MOCK_IDS.annaUser,
    name: 'Home Assistant',
    createdAgoMs: 12 * DAY_MS,
    usedAgoMs: 2 * HOUR_MS,
  },
];

const INVITATION_SEEDS: readonly SeedInvitation[] = [
  {
    id: MOCK_IDS.validInvitation,
    token: MOCK_INVITATION_TOKENS.valid,
    createdBy: MOCK_IDS.lenaUser,
    createdAgoMs: DAY_MS,
    expiresInMs: 6 * DAY_MS,
    status: 'valid',
    note: 'for Mum',
  },
  {
    id: MOCK_IDS.expiredInvitation,
    token: MOCK_INVITATION_TOKENS.expired,
    createdBy: MOCK_IDS.lenaUser,
    createdAgoMs: 9 * DAY_MS,
    expiresInMs: -2 * DAY_MS,
    status: 'valid',
  },
  {
    id: MOCK_IDS.revokedInvitation,
    token: MOCK_INVITATION_TOKENS.revoked,
    createdBy: MOCK_IDS.lenaUser,
    createdAgoMs: 3 * DAY_MS,
    expiresInMs: 4 * DAY_MS,
    status: 'revoked',
  },
  {
    id: MOCK_IDS.redeemedInvitation,
    token: MOCK_INVITATION_TOKENS.redeemed,
    createdBy: MOCK_IDS.lenaUser,
    createdAgoMs: 4 * DAY_MS,
    expiresInMs: 3 * DAY_MS,
    status: 'redeemed',
    redeemedBy: MOCK_IDS.bertUser,
  },
  {
    id: MOCK_IDS.redeemedDeletedUserInvitation,
    token: MOCK_INVITATION_TOKENS.redeemedDeletedUser,
    createdBy: MOCK_IDS.lenaUser,
    createdAgoMs: 5 * DAY_MS,
    expiresInMs: 2 * DAY_MS,
    status: 'redeemed',
    redeemedBy: null,
  },
  {
    id: MOCK_IDS.deletedIssuerInvitation,
    token: MOCK_INVITATION_TOKENS.deletedIssuer,
    createdBy: null,
    createdAgoMs: 12 * HOUR_MS,
    expiresInMs: 6 * DAY_MS + 12 * HOUR_MS,
    status: 'valid',
  },
];

function derive(
  base: 'user' | 'admin' | 'signed-out',
  overrides: Partial<ScenarioPreset>,
): ScenarioPreset {
  return { ...BASE_PRESETS[base], ...overrides };
}

const ACCOUNTS_PRESETS: Record<AccountsScenarioName, ScenarioPreset> = {
  // Anna signed in (strict passwords) with direct, room-derived and user-group rights (FR-PERM-010).
  'profile-rights': derive('user', {
    speakers: SPEAKER_SEEDS,
    world: buildWorld({
      strict: true,
      sessions: [ANNA_DEVICE_SESSIONS[0]!],
      phones: ANNA_PHONES,
      deviceTokens: ANNA_PROGRAMS,
      directGrants: { [MOCK_IDS.annaUser]: MIXED_DIRECT_GRANTS },
      defaultGroupGrants: MIXED_DEFAULT_GROUP_GRANTS,
    }),
  }),
  // Anna with the current device and one other device.
  'two-sessions': derive('user', {
    currentUser: { ...ANNA_USER, sessionCount: 2 },
    world: buildWorld({ strict: true, sessions: ANNA_DEVICE_SESSIONS.slice(0, 2) }),
  }),
  // Anna at the five-session cap (NFR-AUTH-004), one device without a label.
  'many-sessions': derive('user', {
    currentUser: { ...ANNA_USER, sessionCount: 5 },
    world: buildWorld({ strict: true, sessions: ANNA_DEVICE_SESSIONS }),
  }),
  // The browser is signed out; Anna holds five sessions elsewhere. The next sign-in ends the least recently used.
  'many-sessions-signed-out': derive('signed-out', {
    world: buildWorld({
      strict: true,
      sessions: ANNA_DEVICE_SESSIONS.map((session) => ({ ...session, current: false })),
    }),
  }),
  // Lena and Bert are administrators, so either can lose the status (no last-administrator refusal).
  'two-admins': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    world: buildWorld({ strict: true, adminIds: [MOCK_IDS.lenaUser, MOCK_IDS.bertUser] }),
  }),
  // All four invitation states plus deleted-user fallbacks (FR-AUTH-014).
  invitations: derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    world: buildWorld({ strict: true, invitations: INVITATION_SEEDS }),
  }),
  // Lena (administrator) reads Bert, a standard user with direct, room-derived and user-group rights (FR-PERM-010).
  'admin-user-rights': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: SPEAKER_SEEDS,
    world: buildWorld({
      strict: true,
      directGrants: { [MOCK_IDS.bertUser]: MIXED_DIRECT_GRANTS },
      defaultGroupGrants: MIXED_DEFAULT_GROUP_GRANTS,
    }),
  }),
  // Lena (administrator) and 25 more users with 40-character names: a long users list (NFR-APP-002).
  'many-users': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    world: buildWorld({ strict: true, extraUsers: 25 }),
  }),
  // Signed out; sign-in and reset-code recovery for Anna are paused for 30 seconds (NFR-AUTH-005).
  throttled: derive('signed-out', {
    world: buildWorld({
      strict: true,
      throttles: [{ username: 'anna', failures: 5, lockedForMs: 30_000 }],
    }),
  }),
};

/**
 * C2 scenarios: a household with a speaker, a room, a speaker group, a playback session and one
 * pending speaker (the rooms and speaker group of `buildWorld`). The stream faults are driven by the control
 * handle (`dropStreams`, `signOutStreams`, ...); `stream-expired` loads with its first open
 * refused as expired.
 */
const LIVE_USER = derive('user', {
  playbackSessions: [KITCHEN_PLAYBACK_SESSION],
  pendingSpeakers: SEED_PENDING_SPEAKERS.slice(0, 1),
  world: buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    directGrants: sessionOriginGrants(ANNA_USER, [KITCHEN_PLAYBACK_SESSION]),
  }),
});
const LIVE_PRESETS: Record<LiveScenarioName, ScenarioPreset> = {
  live: LIVE_USER,
  'live-admin': derive('admin', {
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: SEED_PENDING_SPEAKERS.slice(0, 1),
    world: buildWorld({ strict: true }),
  }),
  // Streams are dropped and resumed by the tests (dropStreams); loads like `live`.
  'stream-drop': LIVE_USER,
  'stream-expired': { ...LIVE_USER, streamOpenFaults: [{ kind: 'access_expired' }] },
};

/**
 * C3 speaker scenarios (CD3). The four adopted speakers:
 * - Kitchen: online, idle, in the Kitchen room, outputs analog and hdmi; its logs hold a line with
 *   `<b>` markup (it must be shown as text).
 * - Living room left: offline since 08:12, no room, with logs (an offline speaker keeps its logs).
 * - Living room right: online, idle, in the Living room, no uploaded logs (`lines: []`).
 * - Deck: online and playing in an individual session started by Anna (origin: the speaker),
 *   in the Patio room, three outputs.
 *
 * `speakers`: Anna, a standard user. Use on all four (direct grants; Kitchen and Deck also through
 * the Kitchen and Patio rooms), Manage only on Deck (direct); she sees the Kitchen and Patio rooms but not
 * the Living room, so Living room right shows a hidden room.
 * `speakers-manage`: Anna with Manage on all four speakers and on the three rooms.
 * `speakers-admin`: Lena, an administrator; sees everything, with heartbeats and logs.
 * Faults come from the control handle: `setSpeakerOnline`, `setSpeakerOutputs`, `setStopFailure`,
 * and `setFault` for any route.
 */
export const DECK_PLAYBACK_SESSION: PlaybackSession = {
  id: MOCK_IDS.deckSession,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'speaker', id: MOCK_IDS.deckSpeaker },
  originName: 'Deck',
  source: { kind: 'bluetooth', displayName: "Anna's phone" },
  sourceSpeakerId: MOCK_IDS.deckSpeaker,
  lifecycle: 'active',
  sourceStatus: 'connected',
  sourceDeadlineAt: null,
  masterVolume: null,
  members: [
    {
      speaker: { id: MOCK_IDS.deckSpeaker, name: 'Deck', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 65,
      outputVolume: 65,
    },
  ],
  skippedSpeakerIds: [],
  startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' },
  startedAt: '2026-11-21T09:50:00Z',
};

/**
 * Anna's direct grants in `speakers` and `speakers-manage`. Deck carries a direct Manage grant in
 * both: room Manage on Patio gives Use, not Manage, on Deck (FR-PERM-007), and the scenarios keep
 * Manage on Deck. Effective: Use on all four speakers (Kitchen also through room Kitchen, Deck also
 * through room Patio); Manage on Deck only, or on everything with `manageAll`.
 */
function speakerGrants(manageAll: boolean): SeedGrants {
  return {
    speakers: [
      { itemId: MOCK_IDS.kitchenSpeaker, manage: manageAll },
      { itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: manageAll },
      { itemId: MOCK_IDS.livingRoomRightSpeaker, manage: manageAll },
      { itemId: MOCK_IDS.deckSpeaker, manage: true },
    ],
    rooms: [
      { itemId: MOCK_IDS.kitchenRoom, manage: manageAll },
      { itemId: MOCK_IDS.patioRoom, manage: true },
      ...(manageAll ? [{ itemId: MOCK_IDS.livingRoom, manage: true }] : []),
    ],
  };
}

const SPEAKER_USER = derive('user', {
  playbackSessions: [DECK_PLAYBACK_SESSION],
  pendingSpeakers: [],
  speakers: SPEAKER_SEEDS,
  world: buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    directGrants: { [MOCK_IDS.annaUser]: speakerGrants(false) },
  }),
});

const SPEAKER_PRESETS: Record<SpeakerScenarioName, ScenarioPreset> = {
  speakers: SPEAKER_USER,
  'speakers-manage': {
    ...SPEAKER_USER,
    world: buildWorld({
      strict: true,
      sessions: [ANNA_DEVICE_SESSIONS[0]!],
      directGrants: { [MOCK_IDS.annaUser]: speakerGrants(true) },
    }),
  },
  'speakers-admin': derive('admin', {
    playbackSessions: [DECK_PLAYBACK_SESSION],
    pendingSpeakers: [],
    speakers: SPEAKER_SEEDS,
    world: buildWorld({ strict: true }),
  }),
};

/**
 * C3.2 adoption scenarios (CD3): Lena (administrator) with the four adopted speakers of
 * `speakers-admin`, so `Kitchen` is a taken name.
 * `pending-several`: four pending speakers. Kitchen (code `7KQ2-M9XD`) and Patio (`B4TN-5RHW`) as in
 *   `admin`; Hallway (code `C8VM-2ZPA`) whose code has expired (`pairingCodeExpiresAt` null, every
 *   code is refused); Garage, whose node has not shown a code yet (null, none stored).
 * Controls: `addPendingNode`, `getPairingCode`, `setSpeakerOnline` (an adopted
 * speaker is offline, "Connecting", until its first heartbeat).
 */
export const PENDING_IDS = {
  hallway: '0193a5f2-7c1e-7000-8000-000000000403',
  garage: '0193a5f2-7c1e-7000-8000-000000000404',
} as const;

const PENDING_PRESETS: Record<PendingScenarioName, ScenarioPreset> = {
  'pending-several': derive('admin', {
    playbackSessions: [DECK_PLAYBACK_SESSION],
    pendingSpeakers: [
      ...SEED_PENDING_SPEAKERS,
      {
        id: PENDING_IDS.hallway,
        placeholderName: 'pi-hallway',
        nodeIdentity: 'sha256:2c624232cdd221771294dfbb310aca000a0df6ac8b66b696d90ef06fdefb64a3',
        address: '192.168.1.43',
        firstSeenAt: '2026-11-21T08:00:00Z',
        pairingCodeExpiresAt: null,
      },
      {
        id: PENDING_IDS.garage,
        placeholderName: 'pi-garage',
        nodeIdentity: 'sha256:19581e27de7ced00ff1ce50b2047e7a567c76b1cbaebabe5ef03f7c3017bb5b7',
        address: '192.168.1.44',
        firstSeenAt: '2026-11-21T09:50:00Z',
        pairingCodeExpiresAt: null,
      },
    ],
    pairingCodes: { ...SEED_PAIRING_CODES, [PENDING_IDS.hallway]: 'C8VM-2ZPA' },
    speakers: SPEAKER_SEEDS,
    world: buildWorld({ strict: true }),
  }),
};

/**
 * C4.3 room scenarios (CD4). Five rooms and six adopted speakers (the four of C3 plus two in the Attic):
 * - Kitchen: Kitchen speaker (online), playing a session started by Anna.
 * - Living room: Living room right (online). Living room left is offline and in no room.
 * - Patio: Deck (online), idle.
 * - Study: no member.
 * - Attic: Attic lamp (online) and Attic radio (offline).
 *
 * `rooms`: Anna, a standard user. Use only on Kitchen (so she sees it playing and cannot edit it);
 * Manage on Patio, Study and Attic; the Living room is hidden from her (Living room right shows a
 * hidden room). Manage on the speakers Deck, Attic lamp, Attic radio and Living room left, so she can
 * move those; Living room right she can use but not manage.
 * `rooms-manage`: Anna with Manage on every room and every speaker.
 * `rooms-admin`: Lena, an administrator.
 * `rooms-admin-empty`: no room and no speaker, Lena.
 * Controls: `startRoomPlayback`, `stopRoomPlayback`, `setRoomStopFailure`, `setSpeakerOnline`,
 * `setStopFailure`, `setFault`.
 */
const ATTIC_SPEAKER_SEEDS: readonly MockSpeakerSeed[] = [
  {
    id: MOCK_IDS.atticLampSpeaker,
    name: 'Attic lamp',
    description: null,
    roomId: MOCK_IDS.atticRoom,
    online: true,
    lastHeartbeatAt: '2026-11-21T09:59:45Z',
    savedVolume: 50,
    outputs: SPEAKER_OUTPUTS,
    selectedOutputId: 'analog',
    logs: null,
  },
  {
    id: MOCK_IDS.atticRadioSpeaker,
    name: 'Attic radio',
    description: 'Old radio on the shelf',
    roomId: MOCK_IDS.atticRoom,
    online: false,
    lastHeartbeatAt: '2026-11-21T07:30:00Z',
    savedVolume: 35,
    outputs: SPEAKER_OUTPUTS,
    selectedOutputId: 'analog',
    logs: null,
  },
];
const ROOM_SPEAKER_SEEDS: readonly MockSpeakerSeed[] = [...SPEAKER_SEEDS, ...ATTIC_SPEAKER_SEEDS];
const ROOM_SEEDS: readonly SeedRoom[] = [
  { id: MOCK_IDS.kitchenRoom, name: 'Kitchen', description: 'Open plan, next to the dining table' },
  { id: MOCK_IDS.livingRoom, name: 'Living room' },
  { id: MOCK_IDS.patioRoom, name: 'Patio' },
  { id: MOCK_IDS.studyRoom, name: 'Study' },
  { id: MOCK_IDS.atticRoom, name: 'Attic', description: 'Under the roof' },
];

function roomGrants(manageAll: boolean): SeedGrants {
  const speakerGrant = (itemId: string, manage: boolean) => ({ itemId, manage });
  return {
    speakers: [
      speakerGrant(MOCK_IDS.livingRoomLeftSpeaker, true),
      speakerGrant(MOCK_IDS.livingRoomRightSpeaker, manageAll),
      speakerGrant(MOCK_IDS.deckSpeaker, true),
      speakerGrant(MOCK_IDS.atticLampSpeaker, true),
      speakerGrant(MOCK_IDS.atticRadioSpeaker, true),
      ...(manageAll ? [speakerGrant(MOCK_IDS.kitchenSpeaker, true)] : []),
    ],
    rooms: [
      { itemId: MOCK_IDS.kitchenRoom, manage: manageAll },
      { itemId: MOCK_IDS.patioRoom, manage: true },
      { itemId: MOCK_IDS.studyRoom, manage: true },
      { itemId: MOCK_IDS.atticRoom, manage: true },
      ...(manageAll ? [{ itemId: MOCK_IDS.livingRoom, manage: true }] : []),
    ],
  };
}

const ROOMS_USER = derive('user', {
  playbackSessions: [KITCHEN_PLAYBACK_SESSION],
  pendingSpeakers: [],
  speakers: ROOM_SPEAKER_SEEDS,
  world: buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    rooms: ROOM_SEEDS,
    directGrants: { [MOCK_IDS.annaUser]: roomGrants(false) },
  }),
});

/**
 * The household of `rooms-admin` with the Spotify experiment on. Visible: the Kitchen, Deck (a Spotify session runs
 * on it) and the offline Living room left speakers, and the Living room (in use). `spotify` has no key yet,
 * `spotify-key` has one and the receiver software is ready, and Spotify plays (FR-AUDIO-004, invented songs): on the
 * Deck speaker with a song, in the Attic (also visible) paused with a song, and on Living room right without one.
 */
const SPOTIFY_SEED: MockSpotifySeed = {
  visible: [
    { kind: 'speaker', id: MOCK_IDS.kitchenSpeaker },
    { kind: 'speaker', id: MOCK_IDS.deckSpeaker },
    { kind: 'speaker', id: MOCK_IDS.livingRoomLeftSpeaker },
    { kind: 'room', id: MOCK_IDS.livingRoom },
  ],
  playing: [{ kind: 'speaker', id: MOCK_IDS.deckSpeaker }],
  busy: [{ kind: 'room', id: MOCK_IDS.livingRoom }],
};

/** What every Spotify session of the mock shares: no user started it. The mock works out `controls` itself. */
function spotifySession(
  session: Pick<PlaybackSession, 'id' | 'origin' | 'originName' | 'members' | 'masterVolume'> &
    Partial<PlaybackSession>,
): PlaybackSession {
  return {
    canControl: true,
    incarnation: 1,
    source: { kind: 'spotify', displayName: session.originName },
    lifecycle: 'active',
    sourceStatus: 'connected',
    sourceDeadlineAt: null,
    controls: [],
    skippedSpeakerIds: [],
    startedBy: null,
    startedAt: '2026-11-19T12:00:00Z',
    ...session,
  };
}

const spotifyMember = (id: string, name: string, individualVolume: number, outputVolume = individualVolume) => ({
  speaker: { id, name, online: true },
  canSetVolume: true,
  status: 'playing' as const,
  individualVolume,
  outputVolume,
});

export const SPOTIFY_SESSIONS: readonly PlaybackSession[] = [
  spotifySession({
    id: MOCK_IDS.deckSpotifySession,
    origin: { kind: 'speaker', id: MOCK_IDS.deckSpeaker },
    originName: 'Deck',
    members: [spotifyMember(MOCK_IDS.deckSpeaker, 'Deck', 40)],
    masterVolume: null,
    spotifyTrack: {
      title: 'Paper Lanterns',
      artist: 'The Invented Tides',
      url: 'https://open.spotify.com/track/mockTrack0000000000001',
      coverId: MOCK_IDS.deckSpotifyCover,
    },
    startedAt: '2026-11-19T12:20:00Z',
  }),
  spotifySession({
    id: MOCK_IDS.atticSpotifySession,
    origin: { kind: 'room', id: MOCK_IDS.atticRoom },
    originName: 'Attic',
    members: [spotifyMember(MOCK_IDS.atticLampSpeaker, 'Attic lamp', 100, 50)],
    masterVolume: 50,
    skippedSpeakerIds: [MOCK_IDS.atticRadioSpeaker],
    sourceStatus: 'paused',
    sourceDeadlineAt: inMinutes(9),
    spotifyTrack: {
      title: 'Low Winter Sun',
      artist: 'Mock Quartet',
      url: 'https://open.spotify.com/track/mockTrack0000000000002',
      coverId: MOCK_IDS.atticSpotifyCover,
    },
    startedAt: '2026-11-19T12:10:00Z',
  }),
  spotifySession({
    id: MOCK_IDS.livingRoomRightSpotifySession,
    origin: { kind: 'speaker', id: MOCK_IDS.livingRoomRightSpeaker },
    originName: 'Living room right',
    members: [spotifyMember(MOCK_IDS.livingRoomRightSpeaker, 'Living room right', 30)],
    masterVolume: null,
  }),
];

const SPOTIFY_ADMIN = derive('admin', {
  playbackSessions: [],
  pendingSpeakers: [],
  speakers: ROOM_SPEAKER_SEEDS,
  world: buildWorld({ strict: true, rooms: ROOM_SEEDS }),
});

const ROOM_PRESETS: Record<RoomScenarioName, ScenarioPreset> = {
  rooms: ROOMS_USER,
  'rooms-manage': {
    ...ROOMS_USER,
    world: buildWorld({
      strict: true,
      sessions: [ANNA_DEVICE_SESSIONS[0]!],
      rooms: ROOM_SEEDS,
      directGrants: { [MOCK_IDS.annaUser]: roomGrants(true) },
    }),
  },
  'rooms-admin': derive('admin', {
    playbackSessions: [KITCHEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    world: buildWorld({ strict: true, rooms: ROOM_SEEDS }),
  }),
  spotify: { ...SPOTIFY_ADMIN, spotify: SPOTIFY_SEED },
  'spotify-key': {
    ...SPOTIFY_ADMIN,
    playbackSessions: SPOTIFY_SESSIONS,
    spotify: {
      ...SPOTIFY_SEED,
      keySet: true,
      visible: [...SPOTIFY_SEED.visible!, { kind: 'room', id: MOCK_IDS.atticRoom }],
      playing: [...SPOTIFY_SEED.playing!, { kind: 'room', id: MOCK_IDS.atticRoom }],
    },
  },
  'rooms-admin-empty': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: [],
    world: buildWorld({ strict: true, rooms: [] }),
  }),
};

/**
 * C4.12 room-plan scenarios (CD4 room-plan flow). The rooms and speakers of `rooms`, no playing session:
 * - Attic: plan 6 m by 4 m; Attic lamp placed at (300, 200), Attic radio (offline) not placed.
 * - Kitchen: plan 4.5 m by 3.5 m; the Kitchen speaker placed at (200, 100).
 * - Patio (Deck), Study (no member), Living room: no plan.
 *
 * `room-plan`: Anna, a standard user, with the rights of `rooms`: Manage on Attic, Patio and Study
 * (she creates, resizes and deletes plans and places speakers there; she can move Deck, Attic lamp and
 * Attic radio), Use only on Kitchen (she reads its plan and cannot change it); Living room is hidden.
 * `room-plan-none`: Anna with the same rights and no plan anywhere (the empty state, create).
 * Controls: `putRoomPlanExternally`, `setSpeakerPositionExternally`,
 * `setSpeakerOnline`, `setFault`, `replaceDirectGrants`.
 */
const ROOM_PLAN_SEEDS: readonly MockRoomPlanSeed[] = [
  {
    roomId: MOCK_IDS.atticRoom,
    width: 600,
    height: 400,
    positions: [{ speakerId: MOCK_IDS.atticLampSpeaker, x: 300, y: 200 }],
  },
  {
    roomId: MOCK_IDS.kitchenRoom,
    width: 450,
    height: 350,
    positions: [{ speakerId: MOCK_IDS.kitchenSpeaker, x: 200, y: 100 }],
  },
];

const ROOM_PLAN_USER = derive('user', {
  playbackSessions: [],
  pendingSpeakers: [],
  speakers: ROOM_SPEAKER_SEEDS,
  roomPlans: ROOM_PLAN_SEEDS,
  world: buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    rooms: ROOM_SEEDS,
    directGrants: { [MOCK_IDS.annaUser]: roomGrants(false) },
  }),
});

const ROOM_PLAN_PRESETS: Record<RoomPlanScenarioName, ScenarioPreset> = {
  'room-plan': ROOM_PLAN_USER,
  'room-plan-none': { ...ROOM_PLAN_USER, roomPlans: [] },
};

/**
 * C4.4 speaker-group scenarios (CD4). They reuse the rooms and speakers of the C4.3 scenarios, so one
 * scenario shows rooms and groups together:
 * - Evening: Living room right and Deck.
 * - Party: Deck and Attic lamp.
 * - Weekend: Kitchen speaker and Living room left.
 * - Garden: Attic lamp and Attic radio (offline), playing a session.
 *
 * `speaker-groups`: Anna, a standard user. Use only on Evening; Manage on Party and Garden; Weekend is
 * hidden from her. She manages the speakers Living room left, Deck, Attic lamp and Attic radio (so she
 * can create a group from them), and only uses Living room right and the Kitchen speaker. Her rooms
 * are those of `rooms`; the Kitchen room plays.
 * `speaker-groups-admin`: Lena, an administrator, with the same groups.
 * Controls: `startSpeakerGroupPlayback`, `stopSpeakerGroupPlayback`, `setSpeakerOnline`,
 * `setStopFailure`, `setFault`.
 */
const GROUP_SEEDS: readonly SeedSpeakerGroup[] = [
  {
    id: MOCK_IDS.eveningSpeakerGroup,
    name: 'Evening',
    description: 'Quiet music after dinner',
    memberIds: [MOCK_IDS.livingRoomRightSpeaker, MOCK_IDS.deckSpeaker],
  },
  {
    id: MOCK_IDS.partySpeakerGroup,
    name: 'Party',
    memberIds: [MOCK_IDS.deckSpeaker, MOCK_IDS.atticLampSpeaker],
  },
  {
    id: MOCK_IDS.weekendSpeakerGroup,
    name: 'Weekend',
    memberIds: [MOCK_IDS.kitchenSpeaker, MOCK_IDS.livingRoomLeftSpeaker],
  },
  {
    id: MOCK_IDS.gardenSpeakerGroup,
    name: 'Garden',
    description: 'Everything outdoors and in the attic',
    memberIds: [MOCK_IDS.atticLampSpeaker, MOCK_IDS.atticRadioSpeaker],
  },
];

export const GARDEN_PLAYBACK_SESSION: PlaybackSession = {
  id: MOCK_IDS.gardenSession,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'speakerGroup', id: MOCK_IDS.gardenSpeakerGroup },
  originName: 'Garden',
  source: { kind: 'bluetooth', displayName: "Anna's phone" },
  sourceSpeakerId: MOCK_IDS.atticLampSpeaker,
  lifecycle: 'active',
  sourceStatus: 'connected',
  sourceDeadlineAt: null,
  masterVolume: 50,
  members: [
    {
      speaker: { id: MOCK_IDS.atticLampSpeaker, name: 'Attic lamp', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 100,
      outputVolume: 50,
    },
  ],
  skippedSpeakerIds: [MOCK_IDS.atticRadioSpeaker],
  startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' },
  startedAt: '2026-11-19T12:00:00Z',
};

const GROUP_USER_GRANTS: SeedGrants = {
  ...roomGrants(false),
  speakerGroups: [
    { itemId: MOCK_IDS.eveningSpeakerGroup, manage: false },
    { itemId: MOCK_IDS.partySpeakerGroup, manage: true },
    { itemId: MOCK_IDS.gardenSpeakerGroup, manage: true },
  ],
};

const GROUPS_USER = derive('user', {
  playbackSessions: [KITCHEN_PLAYBACK_SESSION, GARDEN_PLAYBACK_SESSION],
  pendingSpeakers: [],
  speakers: ROOM_SPEAKER_SEEDS,
  world: buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    rooms: ROOM_SEEDS,
    speakerGroups: GROUP_SEEDS,
    directGrants: { [MOCK_IDS.annaUser]: GROUP_USER_GRANTS },
  }),
});

const GROUP_PRESETS: Record<GroupScenarioName, ScenarioPreset> = {
  'speaker-groups': GROUPS_USER,
  'speaker-groups-admin': derive('admin', {
    playbackSessions: [KITCHEN_PLAYBACK_SESSION, GARDEN_PLAYBACK_SESSION],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    world: buildWorld({ strict: true, rooms: ROOM_SEEDS, speakerGroups: GROUP_SEEDS }),
  }),
};

/**
 * C4.11 user-group scenarios (CD4 permissions flow). The rooms, speakers and speaker groups of
 * `speaker-groups`, and three user groups (the default group always exists, so an empty list is
 * impossible):
 * - Default (default group; Anna, Bert, Lena): Use on the Evening speaker group.
 * - Kids (Anna, Bert): Use on the Kitchen room, Use on Evening (overlaps Default, FR-PERM-003),
 *   Manage on Party, Manage on the Living room left speaker.
 * - Guests: no members, no grants.
 * Anna also holds direct Use on Living room left (Kids adds Manage, FR-PERM-003) and direct Manage
 * on the Patio room; Bert has no direct grants.
 *
 * `user-groups-admin`: Lena, an administrator, on these groups (UL, UD, members and access editors).
 * `user-groups`: Anna, a standard user, in the same world: every user-group operation answers `403`
 * (NA-1, E3) and `getUserRights` shows her group provenance (ER-1, ER-2).
 * Controls: `deleteUserGroup` and `deleteAccount` (another administrator's change, E5, E6, E12),
 * `replaceDirectGrants`, `setFault`.
 */
const KIDS_GROUP_GRANTS: SeedGrants = {
  speakers: [{ itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: true }],
  rooms: [{ itemId: MOCK_IDS.kitchenRoom, manage: false }],
  speakerGroups: [
    { itemId: MOCK_IDS.eveningSpeakerGroup, manage: false },
    { itemId: MOCK_IDS.partySpeakerGroup, manage: true },
  ],
};

const USER_GROUP_WORLD: WorldOptions = {
  strict: true,
  rooms: ROOM_SEEDS,
  speakerGroups: GROUP_SEEDS,
  defaultGroupGrants: { speakerGroups: [{ itemId: MOCK_IDS.eveningSpeakerGroup, manage: false }] },
  directGrants: {
    [MOCK_IDS.annaUser]: {
      speakers: [{ itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: false }],
      rooms: [{ itemId: MOCK_IDS.patioRoom, manage: true }],
    },
  },
  userGroups: [
    {
      id: MOCK_IDS.kidsUserGroup,
      name: 'Kids',
      grants: KIDS_GROUP_GRANTS,
      memberIds: [MOCK_IDS.annaUser, MOCK_IDS.bertUser],
    },
    { id: MOCK_IDS.guestsUserGroup, name: 'Guests', memberIds: [] },
  ],
};

const USER_GROUP_PRESETS: Record<UserGroupScenarioName, ScenarioPreset> = {
  'user-groups': derive('user', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    world: buildWorld({ ...USER_GROUP_WORLD, sessions: [ANNA_DEVICE_SESSIONS[0]!] }),
  }),
  'user-groups-admin': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    world: buildWorld(USER_GROUP_WORLD),
  }),
};

/**
 * C5.1 playback scenarios (CD5: start-playback, playback-sessions, stop-playback). The speakers,
 * rooms and speaker groups of `speaker-groups`, plus the speaker group Quiet without members:
 * - Speakers: Kitchen (online, room Kitchen), Living room left (offline, no room), Living room
 *   right (online, Living room), Deck (online, Patio), Attic lamp (online, Attic), Attic radio
 *   (offline, Attic).
 * - Rooms: Kitchen, Living room, Patio, Study (no members), Attic. Speaker groups: Evening (Living
 *   room right, Deck), Party (Deck, Attic lamp), Weekend (Kitchen, Living room left), Garden (Attic
 *   lamp, Attic radio), Quiet (none).
 * Anna, a standard user, has Use on every speaker, on the rooms except the Living room, and on
 * every speaker group (Manage on Quiet only, for the "Add speakers" link of E5).
 *
 * `playback`: Anna's Kitchen room session (connected, visible) and Lena's Living room session
 * (origin hidden from Anna, member Living room right, so that speaker and Evening read `busy`).
 * Starts that exercise every rule: Deck or Party or Patio start cleanly; Attic and Garden skip the
 * offline Attic radio; Weekend is `speaker_busy` with the Kitchen session's ID; Evening is
 * `speaker_busy` without a session ID; Living room left is `speaker_offline`; Study is
 * `no_online_member`; Quiet is `group_empty`.
 * `playback-several`: the Kitchen session (connected), a Deck session waiting for a phone (its
 * member plays: it holds authority), a Garden session (connected, Attic radio skipped) and Lena's
 * hidden Living room session: three listed sessions.
 * `playback-bluetooth`: one Deck session started by Anna, waiting for a phone (deadline two minutes
 * after load), for the waiting panel and the countdown. For the pairing card, load this scenario and
 * call `requestBluetoothPairing(MOCK_IDS.deckSession, code)`: the session then carries a pending
 * `bluetoothPairing` (expiring at the earlier of 60 s and the source deadline), visible to its starter Anna.
 * `playback-cover`: Anna's Kitchen session with a phone that plays a song with a cover and takes all
 * four controls (FEAT-164; open with `?mockScenario=playback-cover`). Its controls:
 * `setBluetoothTrack`, `setBluetoothCover`, `setBluetoothPlayback`, `setBluetoothPhone`. A pairing that is
 * accepted and then connects remembers the phone for the starter; here their next start on that speaker
 * connects it by itself after a moment (FR-AUDIO-024).
 * Controls: `setStartFault` (node_refused, node_timeout), `setSessionState` (the phone connects,
 * reconnect wait, source error, Starting), `setStopFailure` (refused or
 * unconfirmed per speaker), `endPlaybackSession`, `setSpeakerOnline`, `setDelayMs` (a start then
 * shows Starting for that long before it answers), `setFault`.
 */
const PLAYBACK_GROUP_SEEDS: readonly SeedSpeakerGroup[] = [
  ...GROUP_SEEDS,
  { id: MOCK_IDS.quietSpeakerGroup, name: 'Quiet', memberIds: [] },
];

const PLAYBACK_USER_GRANTS: SeedGrants = {
  speakers: [
    MOCK_IDS.kitchenSpeaker,
    MOCK_IDS.livingRoomLeftSpeaker,
    MOCK_IDS.livingRoomRightSpeaker,
    MOCK_IDS.deckSpeaker,
    MOCK_IDS.atticLampSpeaker,
    MOCK_IDS.atticRadioSpeaker,
  ].map((itemId) => ({ itemId, manage: false })),
  rooms: [MOCK_IDS.kitchenRoom, MOCK_IDS.patioRoom, MOCK_IDS.studyRoom, MOCK_IDS.atticRoom].map(
    (itemId) => ({ itemId, manage: false }),
  ),
  speakerGroups: [
    { itemId: MOCK_IDS.eveningSpeakerGroup, manage: false },
    { itemId: MOCK_IDS.partySpeakerGroup, manage: false },
    { itemId: MOCK_IDS.weekendSpeakerGroup, manage: false },
    { itemId: MOCK_IDS.gardenSpeakerGroup, manage: false },
    { itemId: MOCK_IDS.quietSpeakerGroup, manage: true },
  ],
};

/** Lena's Living room session: its origin is hidden from Anna, its member Living room right is busy for her. */
export const HIDDEN_LIVING_ROOM_SESSION: PlaybackSession = {
  ...LIVING_ROOM_PLAYBACK_SESSION,
  sourceSpeakerId: MOCK_IDS.livingRoomRightSpeaker,
  members: [
    {
      speaker: { id: MOCK_IDS.livingRoomRightSpeaker, name: 'Living room right', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 55,
      outputVolume: 33,
    },
  ],
};

/** Anna's Deck session waiting for a phone (NFR-PLAY-002: the start answered before the source). */
export const DECK_WAITING_SESSION: PlaybackSession = {
  id: MOCK_IDS.deckSession,
  canControl: true,
  incarnation: 1,
  origin: { kind: 'speaker', id: MOCK_IDS.deckSpeaker },
  originName: 'Deck',
  source: { kind: 'bluetooth', displayName: 'Bluetooth' },
  sourceSpeakerId: MOCK_IDS.deckSpeaker,
  lifecycle: 'active',
  sourceStatus: 'waiting',
  sourceDeadlineAt: inMinutes(2),
  masterVolume: null,
  members: [
    {
      speaker: { id: MOCK_IDS.deckSpeaker, name: 'Deck', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 65,
      outputVolume: 65,
    },
  ],
  skippedSpeakerIds: [],
  startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' },
  startedAt: inMinutes(0),
};

const playbackPreset = (playbackSessions: readonly PlaybackSession[]): ScenarioPreset =>
  derive('user', {
    playbackSessions,
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    world: buildWorld({
      strict: true,
      sessions: [ANNA_DEVICE_SESSIONS[0]!],
      rooms: ROOM_SEEDS,
      speakerGroups: PLAYBACK_GROUP_SEEDS,
      directGrants: { [MOCK_IDS.annaUser]: PLAYBACK_USER_GRANTS },
    }),
  });

const PLAYBACK_PRESETS: Record<PlaybackScenarioName, ScenarioPreset> = {
  playback: playbackPreset([KITCHEN_PLAYBACK_SESSION, HIDDEN_LIVING_ROOM_SESSION]),
  'playback-several': playbackPreset([
    KITCHEN_PLAYBACK_SESSION,
    DECK_WAITING_SESSION,
    GARDEN_PLAYBACK_SESSION,
    HIDDEN_LIVING_ROOM_SESSION,
  ]),
  'playback-bluetooth': playbackPreset([DECK_WAITING_SESSION]),
  'playback-cover': {
    ...playbackPreset([
      {
        ...KITCHEN_PLAYBACK_SESSION,
        bluetoothTrack: { title: 'Glass Harbour', artist: 'Mock Duo', coverId: MOCK_IDS.kitchenCover },
      },
    ]),
    connectsRememberedPhones: true,
  },
};

/**
 * C6.1 library scenarios (CD6: libraries, browse-library). The world of the playback scenarios
 * (speakers, rooms, speaker groups) without sessions; Anna holds Use grants (so `library_browse`),
 * Bert holds none, Lena is the administrator.
 * Libraries (`LIBRARY_SEEDS`): Music (server folder, published, enabled, available; the big tree:
 * nested folders, a folder of 500 entries, an empty folder, a folder without a supported file, long
 * names, a path of seven levels, entries with and without `supported`), Family NAS (share,
 * published, available), Podcasts (unpublished), Old archive (share, published, not available),
 * Radio recordings (published, disabled) and New share (unpublished, not checked, empty).
 * A reader sees only Music and Family NAS.
 * `libraries`: Lena (administrator) signed in. `libraries-user`: Anna. `libraries-empty`: Lena, no library.
 * FEAT-021.7 (library rights, ADR 0063): `libraries-rights`: Lena, the six libraries plus Uploads
 * (server-created, writable, unpublished) and Shared drive (typed path, writable, published); Music
 * is the read-only server folder, Family NAS the share. `libraries-grant-use`: Bert (no playback
 * grant) holds Use on Podcasts (unpublished), Old archive (not mounted: browsing answers 409) and
 * Shared drive.
 * Controls: `deleteLibraryExternally`, `setLibraryPublishedExternally`,
 * `setLibraryEnabledExternally`, `setLibraryInUse`, `cutLibraryCovers`, `addLibraryEntries`, `removeLibraryEntry`,
 * `setFault`, `setDelayMs`. New libraries start unpublished and
 * available; a root under `/mnt/offline` is not mounted, one under `/nonexistent` is refused.
 */
const BERT_USER: Me = {
  id: MOCK_IDS.bertUser,
  username: 'Bert',
  avatar: null,
  isAdmin: false,
  createdAt: '2026-11-19T10:30:00Z',
  sessionCount: 1,
};

const libraryWorld = (): MockWorldSeed =>
  buildWorld({
    strict: true,
    rooms: ROOM_SEEDS,
    speakerGroups: PLAYBACK_GROUP_SEEDS,
    directGrants: { [MOCK_IDS.annaUser]: PLAYBACK_USER_GRANTS },
  });

/** The library world with Bert holding the given grants (and no playback target grant): FEAT-021.7. */
const libraryGrantWorld = (bertGrants: SeedGrants): MockWorldSeed =>
  buildWorld({
    strict: true,
    rooms: ROOM_SEEDS,
    speakerGroups: PLAYBACK_GROUP_SEEDS,
    directGrants: { [MOCK_IDS.annaUser]: PLAYBACK_USER_GRANTS, [MOCK_IDS.bertUser]: bertGrants },
  });

const LIBRARY_PRESETS: Record<LibraryScenarioName, ScenarioPreset> = {
  libraries: derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_SEEDS,
    world: libraryWorld(),
  }),
  'libraries-user': derive('user', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_SEEDS,
    world: libraryWorld(),
  }),
  'libraries-empty': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: [],
    world: libraryWorld(),
  }),
  'libraries-rights': derive('admin', {
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_RIGHTS_SEEDS,
    world: libraryWorld(),
  }),
  'libraries-grant-use': derive('user', {
    currentUser: BERT_USER,
    playbackSessions: [],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_RIGHTS_SEEDS,
    world: libraryGrantWorld({
      libraries: [
        { itemId: LIBRARY_IDS.podcastsLibrary, manage: false },
        { itemId: LIBRARY_IDS.archiveLibrary, manage: false },
        { itemId: LIBRARY_IDS.sharedDriveLibrary, manage: false },
      ],
    }),
  }),
};

/**
 * C6.2 file-session scenarios (CD6: queue). The world of the library scenarios with its libraries,
 * plus Anna's Patio room session playing files (origin Patio, member Deck, master 70) and the
 * Kitchen Bluetooth session (for `wrong_source`).
 * The Patio queue (`PATIO_QUEUE`, positions 0 to 5): Highway Song.mp3 (played), Night Drive.ogg
 * (skipped: `lastItemError` `unreadable`), Stadium Lights.m4a (current), then the Jazz/Live folder:
 * A Night in Tunisia.flac, Blue in Green (live).flac, So What (live).flac. Revision 3. Music is
 * "in use", so unpublishing, disabling, re-pointing or deleting it answers `library_in_use`.
 * `queue`: playing. `queue-paused`: paused at 1:23 (`mediaPositionMs` 83000). `queue-last-item`:
 * the current item is the last one (Next finishes the playback). `queue-origin-only`: Bert signed in,
 * with Use on the Patio room only (not on Deck, no other grant); the session was started by Lena.
 * Controls: `advanceQueue`, `failQueueItem`, `editQueueElsewhere`,
 * `setPausePosition`, `setStopFailure` (Next at the
 * end then stays stopping), `setSessionState` (source error), `setFault` (`429 rate_limited`).
 */
export const PATIO_FILE_SESSION: PlaybackSession = {
  id: MOCK_IDS.patioFileSession,
  canControl: true,
  incarnation: 4,
  origin: { kind: 'room', id: MOCK_IDS.patioRoom },
  originName: 'Patio',
  source: { kind: 'file', displayName: 'Rock' },
  lifecycle: 'active',
  sourceStatus: 'connected',
  sourceDeadlineAt: null,
  masterVolume: 70,
  members: [
    {
      speaker: { id: MOCK_IDS.deckSpeaker, name: 'Deck', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 65,
      outputVolume: 46,
    },
  ],
  skippedSpeakerIds: [],
  startedBy: { id: MOCK_IDS.annaUser, username: 'Anna' },
  startedAt: '2026-11-21T18:00:00Z',
};

const PATIO_QUEUE: MockQueueSeed = {
  sessionId: MOCK_IDS.patioFileSession,
  items: [
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Rock', 'Highway Song.mp3'] },
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Rock', 'Night Drive.ogg'], failure: 'unreadable' },
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Rock', 'Stadium Lights.m4a'] },
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Jazz', 'Live', 'A Night in Tunisia.flac'] },
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Jazz', 'Live', 'Blue in Green (live).flac'] },
    { libraryId: LIBRARY_IDS.musicLibrary, path: ['Jazz', 'Live', 'So What (live).flac'] },
  ],
  currentPosition: 2,
  queueRevision: 3,
  mediaPositionMs: 0,
  lastItemError: { position: 1, code: 'unreadable' },
};

const queueWorld = (bertGrants?: SeedGrants): MockWorldSeed =>
  buildWorld({
    strict: true,
    sessions: [ANNA_DEVICE_SESSIONS[0]!],
    rooms: ROOM_SEEDS,
    speakerGroups: PLAYBACK_GROUP_SEEDS,
    directGrants: {
      [MOCK_IDS.annaUser]: PLAYBACK_USER_GRANTS,
      ...(bertGrants === undefined ? {} : { [MOCK_IDS.bertUser]: bertGrants }),
    },
  });

const queuePreset = (
  session: PlaybackSession,
  queue: MockQueueSeed,
  overrides: Partial<ScenarioPreset> = {},
): ScenarioPreset =>
  derive('user', {
    playbackSessions: [KITCHEN_PLAYBACK_SESSION, session],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_SEEDS,
    fileQueues: [queue],
    world: queueWorld(),
    ...overrides,
  });

/** The floors of `floors`, the lowest first. */
export const MOCK_FLOORS = {
  basement: { id: '0193a5f2-7c1e-7000-8000-000000000601', name: 'Basement' },
  ground: { id: '0193a5f2-7c1e-7000-8000-000000000602', name: 'Ground floor' },
  upstairs: { id: '0193a5f2-7c1e-7000-8000-000000000603', name: 'Upstairs' },
} as const;

const FLOOR_OF_ROOM: Readonly<Record<string, string>> = {
  [MOCK_IDS.kitchenRoom]: MOCK_FLOORS.ground.id,
  [MOCK_IDS.livingRoom]: MOCK_FLOORS.ground.id,
  [MOCK_IDS.patioRoom]: MOCK_FLOORS.ground.id,
  [MOCK_IDS.studyRoom]: MOCK_FLOORS.upstairs.id,
};

/**
 * `floors`: the household of `rooms-admin` in a house with three floors, the basement empty and the Attic room on
 * none of them. The queue of `queue` plays in the Patio, so there is music to move.
 */
const floorsPreset = (): ScenarioPreset =>
  derive('admin', {
    playbackSessions: [PATIO_FILE_SESSION],
    pendingSpeakers: [],
    speakers: ROOM_SPEAKER_SEEDS,
    libraries: LIBRARY_SEEDS,
    fileQueues: [PATIO_QUEUE],
    floors: Object.values(MOCK_FLOORS),
    world: buildWorld({ strict: true, rooms: ROOM_SEEDS.map((room) => ({ ...room, floorId: FLOOR_OF_ROOM[room.id] ?? null })) }),
  });

const QUEUE_PRESETS: Record<QueueScenarioName, ScenarioPreset> = {
  floors: floorsPreset(),
  queue: queuePreset(PATIO_FILE_SESSION, PATIO_QUEUE),
  'queue-paused': queuePreset(
    { ...PATIO_FILE_SESSION, sourceStatus: 'paused' },
    { ...PATIO_QUEUE, items: PATIO_QUEUE.items.map((item) => ({ ...item, durationMs: 245_000 })), mediaPositionMs: 83_000 },
  ),
  'queue-last-item': queuePreset(
    { ...PATIO_FILE_SESSION, source: { kind: 'file', displayName: 'Live' } },
    { ...PATIO_QUEUE, currentPosition: 5 },
  ),
  // FEAT-021.20: the Uploads library (published here) queued with covers: Album (2 tracks, folder image
  // `cover.jpg`), Podcast (Episode 1 has an embedded picture, Episode 2 none), Inbox (no cover).
  // Current item 0 (Track 1), so Track 2, Episode 1, Episode 2 and Welcome home are pending.
  'queue-covers': queuePreset(
    { ...PATIO_FILE_SESSION, source: { kind: 'file', displayName: 'Album' } },
    {
      sessionId: MOCK_IDS.patioFileSession,
      items: [
        { libraryId: LIBRARY_IDS.uploadsLibrary, path: ['Album'], durationMs: 245_000 },
        { libraryId: LIBRARY_IDS.uploadsLibrary, path: ['Podcast'], durationMs: 1_830_000 },
        { libraryId: LIBRARY_IDS.uploadsLibrary, path: ['Inbox', 'Welcome home.mp3'] },
      ],
      currentPosition: 0,
      mediaPositionMs: 83_000,
    },
    {
      libraries: LIBRARY_RIGHTS_SEEDS.map((library) =>
        library.id === LIBRARY_IDS.uploadsLibrary ? { ...library, published: true } : library,
      ),
    },
  ),
  'queue-origin-only': queuePreset(
    { ...PATIO_FILE_SESSION, startedBy: { id: MOCK_IDS.lenaUser, username: 'Lena' } },
    PATIO_QUEUE,
    {
      currentUser: BERT_USER,
      world: queueWorld({ rooms: [{ itemId: MOCK_IDS.patioRoom, manage: false }] }),
    },
  ),
};

const SCENARIO_PRESETS: Record<MockScenarioName, ScenarioPreset> = {
  ...BASE_PRESETS,
  ...ACCOUNTS_PRESETS,
  ...LIVE_PRESETS,
  ...SPEAKER_PRESETS,
  ...PENDING_PRESETS,
  ...ROOM_PRESETS,
  ...ROOM_PLAN_PRESETS,
  ...GROUP_PRESETS,
  ...USER_GROUP_PRESETS,
  ...PLAYBACK_PRESETS,
  ...LIBRARY_PRESETS,
  ...QUEUE_PRESETS,
};

/** Returns a fresh copy of the seed configuration for a named scenario. */
export function getScenarioConfig(scenario: MockScenarioName): MockScenarioConfig {
  const preset = SCENARIO_PRESETS[scenario];
  const world =
    preset.world ?? buildWorld({ directGrants: sessionOriginGrants(preset.currentUser, preset.playbackSessions) });
  return structuredClone({ ...preset, world });
}
