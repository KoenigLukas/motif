import { randomBytes } from 'node:crypto';
import { expect, request as playwrightRequest, type APIRequestContext, type Page } from '@playwright/test';
import type { components } from '../../src/api/generated/app-api';
import { shell as deShell } from '../../src/i18n/catalogs/de/shell';
import { shell as enShell } from '../../src/i18n/catalogs/en/shell';
import { appLanguage, tokenOf } from '../helpers';
import type {
  Driver,
  FakeSpotify,
  DriverRole,
  GrantResource,
  GrantRight,
  GrantSubject,
  LibraryControls,
  LibraryEntryView,
  LibraryItemRef,
  LibrarySource,
  LibraryView,
  NodeOutput,
  NodeSessionView,
  PendingNode,
  PhoneSong,
  PlaybackSessionView,
  PlaybackTarget,
  QueueEditBinding,
  QueueEditOp,
  QueueView,
  SimFault,
  StackControls,
  TestFloor,
  TestGroup,
  TestLibrary,
  TestNode,
  TestPhone,
  TestPlayback,
  TestRoom,
  TestSession,
  TestSpeaker,
  TestSpeakerGroup,
  TestUser,
  WriteResult,
} from './types';
import { StackFakeSpotify } from './spotify';
import { adoptPending, findPending, SimControl, waitSpeakerOnline } from './sim';

type Schemas = components['schemas'];

function nodeOf(phone: TestPhone): TestNode {
  if (!phone.node) {
    throw new Error('On the stack a phone needs the capture node of its session.');
  }
  return phone.node;
}

const API = '/api/v1';

function requiredEnv(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(
      `${name} is not set. Start the stack and use the integration service (docs/integration.md, "Commands").`,
    );
  }
  return value;
}

let counter = 0;

/** A suffix that is unique per run and per call. */
function uniqueSuffix(): string {
  counter += 1;
  return `${Date.now().toString(36)}${randomBytes(2).toString('hex')}${counter}`;
}

/** A username that is unique per run and per call (3 to 32 characters of the allowed set). */
function uniqueUsername(): string {
  return `it${uniqueSuffix()}`;
}

function firstAdminUser(): TestUser {
  return {
    username: requiredEnv('MOTIF_INTEGRATION_ADMIN_USERNAME'),
    password: requiredEnv('MOTIF_INTEGRATION_ADMIN_PASSWORD'),
    role: 'admin',
  };
}

function newApiContext(origin: string): Promise<APIRequestContext> {
  // The server rejects a state-changing request without its own origin in `Origin` (ADR 0011).
  return playwrightRequest.newContext({
    baseURL: origin,
    ignoreHTTPSErrors: true,
    extraHTTPHeaders: { Origin: origin },
  });
}

/** A driver session is replaced after this long; the stack's access lifetime is one minute. */
const SESSION_REPLACE_MS = 40_000;
/** How long a session that answered getMe is used without asking again. */
const SESSION_CHECK_MS = 10_000;

/** Signs in; waits and tries again while the server throttles sign-ins (429), so parallel workers do not fail. */
async function login(origin: string, user: TestUser): Promise<APIRequestContext> {
  for (let attempt = 1; ; attempt += 1) {
    const api = await newApiContext(origin);
    const response = await api.post(`${API}/auth/login`, {
      data: { username: user.username, password: user.password },
    });
    if (response.status() === 200) {
      return api;
    }
    await api.dispose();
    if (response.status() !== 429 || attempt >= 12) {
      expect(response.status(), `login of ${user.username}: ${await response.text()}`).toBe(200);
    }
    const retryAfter = Number(response.headers()['retry-after']);
    await new Promise((resolve) => setTimeout(resolve, Math.min(Number.isFinite(retryAfter) ? retryAfter * 1000 : 1000, 5000)));
  }
}

/**
 * The one place every driver App API call gets its context from. The context is probed with
 * getMe and the user is signed in again when the server answers 401: the access lifetime on the
 * stack is one minute and the server keeps five sessions per account (D-008), so a parallel
 * sign-in of the same account can end this session at any time.
 */
class UserSession {
  private api?: APIRequestContext;
  private inflight?: Promise<APIRequestContext>;

  constructor(
    private readonly origin: string,
    private readonly user: TestUser,
  ) {}

  fresh(): Promise<APIRequestContext> {
    this.inflight ??= this.refresh().finally(() => {
      this.inflight = undefined;
    });
    return this.inflight;
  }

  private signedInAt = 0;
  private checkedAt = 0;

  private async refresh(): Promise<APIRequestContext> {
    const now = Date.now();
    // A probe that passes just before the access credential expires does not keep the next call
    // from a 401, so the session is replaced well before the one-minute lifetime ends. Between
    // replacements, getMe runs at most every 10 s, which still catches a session ended by a sixth
    // sign-in of the same account without doubling the driver's traffic.
    if (this.api && now - this.signedInAt < SESSION_REPLACE_MS) {
      if (now - this.checkedAt < SESSION_CHECK_MS) {
        return this.api;
      }
      if ((await this.api.get(`${API}/me`)).status() !== 401) {
        this.checkedAt = Date.now();
        return this.api;
      }
    }
    await this.api?.dispose();
    this.api = undefined;
    this.api = await login(this.origin, this.user);
    this.signedInAt = this.checkedAt = Date.now();
    return this.api;
  }

  async dispose(): Promise<void> {
    await this.api?.dispose();
    this.api = undefined;
  }
}

/** Where the stack's library volume is mounted in the server container (stack-control sidecar, I6.1). */
const LIBRARY_VOLUME = '/srv/motif-library-test';

function scratchOf(library: TestLibrary): string {
  if (!library.scratchName) {
    throw new Error(`Library ${library.name} is not a scratch library: libraryControls only change scratch libraries.`);
  }
  return library.scratchName;
}

/** The grant item kind (path segment) and id of a grant resource. */
function itemOf(resource: GrantResource): readonly [string, string] {
  if ('speakerId' in resource) {
    return ['speakers', resource.speakerId];
  }
  if ('library' in resource) {
    return ['libraries', resource.library.id];
  }
  return 'room' in resource ? ['rooms', resource.room.id] : ['speaker-groups', resource.speakerGroup.id];
}

async function signUp(origin: string, link: string, username: string, password: string): Promise<void> {
  const anonymous = await newApiContext(origin);
  try {
    const response = await anonymous.post(`${API}/auth/signup`, { data: { token: tokenOf(link), username, password } });
    expect(response.status(), `signup: ${await response.text()}`).toBe(201);
  } finally {
    await anonymous.dispose();
  }
}

async function inviteAs(session: UserSession): Promise<string> {
  const response = await (await session.fresh()).post(`${API}/invitations`);
  expect(response.status(), `createInvitation: ${await response.text()}`).toBe(201);
  return ((await response.json()) as Schemas['IssuedLink']).link;
}

interface WorkerAdmin {
  readonly user: TestUser;
  readonly session: UserSession;
}

/**
 * One administrator per Playwright worker (each worker is its own process, so this module state is
 * per worker). The driver does all its setup through it, so parallel tests do not sign the first
 * administrator in over and over (five sessions per account, throttled sign-ins).
 */
let workerAdmin: Promise<WorkerAdmin> | undefined;

function workerAdminOf(origin: string): Promise<WorkerAdmin> {
  workerAdmin ??= bootstrapWorkerAdmin(origin).catch((error: unknown) => {
    workerAdmin = undefined;
    throw error;
  });
  return workerAdmin;
}

async function bootstrapWorkerAdmin(origin: string): Promise<WorkerAdmin> {
  const first = new UserSession(origin, firstAdminUser());
  try {
    const username = uniqueUsername();
    const password = `Pw-${randomBytes(9).toString('hex')}`;
    await signUp(origin, await inviteAs(first), username, password);
    const list = await (await first.fresh()).get(`${API}/users`);
    expect(list.status(), `listUsers: ${await list.text()}`).toBe(200);
    const { items } = (await list.json()) as { items: Schemas['User'][] };
    const id = items.find((u) => u.username.toLowerCase() === username.toLowerCase())?.id;
    if (!id) {
      throw new Error(`Worker administrator ${username} is not on the server.`);
    }
    const promote = await (await first.fresh()).put(`${API}/users/${id}/administrator`, { data: { isAdmin: true } });
    expect(promote.status(), `setAdministratorStatus: ${await promote.text()}`).toBe(200);
    const user: TestUser = { username, password, role: 'admin' };
    return { user, session: new UserSession(origin, user) };
  } finally {
    await first.dispose();
  }
}

/** Talks to the stack through the App API over HTTPS and to the control service over HTTP. */
export class StackDriver implements Driver {
  readonly kind = 'stack' as const;
  private readonly origin = requiredEnv('MOTIF_INTEGRATION_ORIGIN');
  /** Sessions of the users this driver signed in, by username; disposed with the driver. */
  private readonly sessions = new Map<string, UserSession>();
  /** Extra contexts opened by openSessions, disposed with the driver. */
  private readonly sessionApis: APIRequestContext[] = [];
  private readonly userIds = new Map<string, string>();
  /** Grant sets the driver wrote, by `subject:id:itemKind`, because the server replaces whole sets. */
  private readonly grantSets = new Map<string, Map<string, boolean>>();
  private readonly memberSets = new Map<string, Set<string>>();

  /**
   * True from stopDatabase until startDatabase succeeds. A test that times out is abandoned without
   * running its `finally`, so dispose() starts the database then and later tests find it running.
   */
  private databaseStopped = false;

  readonly stack: StackControls = {
    stopDatabase: async () => {
      this.databaseStopped = true;
      await this.control('/database/stop');
    },
    startDatabase: async () => {
      await this.control('/database/start');
      this.databaseStopped = false;
    },
    restartServer: () => this.control('/server/restart'),
  };

  /** True once a test took the fake Spotify, whose key dispose() then removes. */
  private spotifyUsed = false;

  fakeSpotify(): FakeSpotify {
    this.spotifyUsed = true;
    return new StackFakeSpotify(requiredEnv('MOTIF_INTEGRATION_CONTROL_URL'));
  }

  firstAdmin(): TestUser {
    return firstAdminUser();
  }

  private newApi(): Promise<APIRequestContext> {
    return newApiContext(this.origin);
  }

  /** The signed-in context of a user; signs the user in again when the server answers 401. */
  private apiOf(user: TestUser): Promise<APIRequestContext> {
    if (user.username === firstAdminUser().username) {
      // Never sign the first administrator in per test: the worker administrator acts for it.
      return this.admin();
    }
    let session = this.sessions.get(user.username);
    if (!session) {
      session = new UserSession(this.origin, user);
      this.sessions.set(user.username, session);
    }
    return session.fresh();
  }

  /** The worker administrator's context, used for all setup (see workerAdmin). */
  private async admin(): Promise<APIRequestContext> {
    return (await workerAdminOf(this.origin)).session.fresh();
  }

  private async userId(user: TestUser): Promise<string> {
    const known = this.userIds.get(user.username);
    if (known) {
      return known;
    }
    const response = await (await this.admin()).get(`${API}/users`);
    expect(response.status(), `listUsers: ${await response.text()}`).toBe(200);
    const { items } = (await response.json()) as { items: Schemas['User'][] };
    const found = items.find((u) => u.username.toLowerCase() === user.username.toLowerCase());
    if (!found) {
      throw new Error(`User ${user.username} is not on the server.`);
    }
    this.userIds.set(user.username, found.id);
    return found.id;
  }

  async createUser(options?: { role?: DriverRole }): Promise<TestUser> {
    const response = await (await this.admin()).post(`${API}/invitations`);
    expect(response.status(), `createInvitation: ${await response.text()}`).toBe(201);
    const link = ((await response.json()) as Schemas['IssuedLink']).link;
    const username = uniqueUsername();
    const password = `Pw-${randomBytes(9).toString('hex')}`;
    await signUp(this.origin, link, username, password);
    const user: TestUser = { username, password, role: 'standard' };
    if (options?.role === 'admin') {
      await this.setRole(user, 'admin');
      return { ...user, role: 'admin' };
    }
    return user;
  }

  async createInvitation(admin: TestUser): Promise<string> {
    const response = await (await this.apiOf(admin)).post(`${API}/invitations`);
    expect(response.status(), `createInvitation: ${await response.text()}`).toBe(201);
    return ((await response.json()) as Schemas['IssuedLink']).link;
  }

  async issueRecoveryLink(admin: TestUser, user: TestUser): Promise<string> {
    const id = await this.userId(user);
    const response = await (await this.apiOf(admin)).post(`${API}/users/${id}/recovery-links`);
    expect(response.status(), `issueRecoveryLink: ${await response.text()}`).toBe(201);
    return ((await response.json()) as Schemas['IssuedLink']).link;
  }

  private async setRole(user: TestUser, role: DriverRole): Promise<void> {
    const id = await this.userId(user);
    const response = await (await this.admin()).put(`${API}/users/${id}/administrator`, {
      data: { isAdmin: role === 'admin' },
    });
    expect(response.status(), `setAdministratorStatus: ${await response.text()}`).toBe(200);
  }

  async openSessions(user: TestUser, count: number): Promise<TestSession[]> {
    const sessions: TestSession[] = [];
    for (let i = 0; i < count; i += 1) {
      const api = await login(this.origin, user);
      this.sessionApis.push(api);
      const list = await api.get(`${API}/me/sessions`);
      expect(list.status(), `listMySessions: ${await list.text()}`).toBe(200);
      const { items } = (await list.json()) as { items: Schemas['AuthSession'][] };
      const current = items.find((s) => s.current);
      if (!current) {
        throw new Error('listMySessions marked no session as current.');
      }
      sessions.push({ id: current.id });
    }
    return sessions;
  }

  async createFloor(options: { name: string }): Promise<TestFloor> {
    const name = `${options.name} ${uniqueSuffix()}`;
    const response = await (await this.admin()).post(`${API}/floors`, { data: { name } });
    expect(response.status(), `createFloor: ${await response.text()}`).toBe(201);
    const { id } = (await response.json()) as Schemas['Floor'];
    this.createdFloors.push(id);
    return { id, name };
  }

  async createRoom(options?: { name?: string; floor?: TestFloor }): Promise<TestRoom> {
    const name = `${options?.name ?? 'Room'} ${uniqueSuffix()}`;
    const response = await (await this.admin()).post(`${API}/rooms`, { data: { name, ...(options?.floor ? { floorId: options.floor.id } : {}) } });
    expect(response.status(), `createRoom: ${await response.text()}`).toBe(201);
    return { id: ((await response.json()) as Schemas['Room']).id, name };
  }

  async renameRoom(room: TestRoom, name: string): Promise<TestRoom> {
    const response = await (await this.admin()).patch(`${API}/rooms/${room.id}`, { data: { name } });
    expect(response.status(), `updateRoom: ${await response.text()}`).toBe(200);
    return { id: room.id, name };
  }

  async deleteRoom(room: TestRoom): Promise<void> {
    const response = await (await this.admin()).delete(`${API}/rooms/${room.id}`);
    expect(response.status(), `deleteRoom: ${await response.text()}`).toBe(200);
  }

  async createSpeakerGroup(options: {
    name?: string;
    description?: string;
    speakerIds: readonly string[];
  }): Promise<TestSpeakerGroup> {
    const name = `${options.name ?? 'Speaker group'} ${uniqueSuffix()}`;
    const response = await (await this.admin()).post(`${API}/speaker-groups`, {
      data: {
        name,
        ...(options.description ? { description: options.description } : {}),
        speakerIds: [...options.speakerIds],
      },
    });
    expect(response.status(), `createSpeakerGroup: ${await response.text()}`).toBe(201);
    return { id: ((await response.json()) as Schemas['SpeakerGroup']).id, name };
  }

  async updateSpeakerGroup(
    group: TestSpeakerGroup,
    change: { name?: string; description?: string; addSpeakerIds?: readonly string[]; removeSpeakerIds?: readonly string[] },
  ): Promise<TestSpeakerGroup> {
    const response = await (await this.admin()).patch(`${API}/speaker-groups/${group.id}`, {
      data: {
        ...change,
        ...(change.addSpeakerIds ? { addSpeakerIds: [...change.addSpeakerIds] } : {}),
        ...(change.removeSpeakerIds ? { removeSpeakerIds: [...change.removeSpeakerIds] } : {}),
      },
    });
    expect(response.status(), `updateSpeakerGroup: ${await response.text()}`).toBe(200);
    return { id: group.id, name: change.name ?? group.name };
  }

  async deleteSpeakerGroup(group: TestSpeakerGroup): Promise<void> {
    const response = await (await this.admin()).delete(`${API}/speaker-groups/${group.id}`);
    expect(response.status(), `deleteSpeakerGroup: ${await response.text()}`).toBe(200);
  }

  async configureSpeaker(speakerId: string, settings: { savedVolume: number; outputId: string }): Promise<void> {
    const updated = await (await this.admin()).patch(`${API}/speakers/${speakerId}`, {
      data: { savedVolume: settings.savedVolume },
    });
    expect(updated.status(), `updateSpeaker: ${await updated.text()}`).toBe(200);
    const selected = await (await this.admin()).put(`${API}/speakers/${speakerId}/outputs`, {
      data: { outputId: settings.outputId },
    });
    expect(selected.status(), `selectSpeakerOutput: ${await selected.text()}`).toBe(200);
  }

  async removeSpeaker(speakerId: string): Promise<void> {
    const response = await (await this.admin()).delete(`${API}/speakers/${speakerId}`);
    expect(response.status(), `removeSpeaker: ${await response.text()}`).toBe(200);
  }

  private async start(api: APIRequestContext, target: PlaybackTarget): Promise<TestPlayback> {
    const id =
      target.kind === 'speaker' ? target.speakerId : target.kind === 'room' ? target.room.id : target.group.id;
    const response = await api.post(`${API}/playback/sessions`, {
      data: { target: { kind: target.kind, id }, source: { kind: 'bluetooth' } },
    });
    expect(response.status(), `startPlayback: ${await response.text()}`).toBe(201);
    const session = (await response.json()) as Schemas['PlaybackSession'];
    return { id: session.id, incarnation: session.incarnation };
  }

  async startPlayback(target: PlaybackTarget): Promise<TestPlayback> {
    return this.start(await this.admin(), target);
  }

  async startPlaybackAs(user: TestUser, target: PlaybackTarget): Promise<TestPlayback> {
    return this.start(await this.apiOf(user), target);
  }

  async stopPlayback(playback: TestPlayback): Promise<number> {
    const response = await (await this.admin()).post(`${API}/playback/sessions/${playback.id}/stop`);
    return response.status();
  }

  async stopPlaybackAs(user: TestUser, playback: TestPlayback): Promise<number> {
    const response = await (await this.apiOf(user)).post(`${API}/playback/sessions/${playback.id}/stop`);
    return response.status();
  }

  async getPlaybackSession(playback: TestPlayback): Promise<PlaybackSessionView> {
    const response = await (await this.admin()).get(`${API}/playback/sessions/${playback.id}`);
    expect(response.status(), `getPlaybackSession: ${await response.text()}`).toBe(200);
    const session = (await response.json()) as Schemas['PlaybackSession'];
    return {
      lifecycle: session.lifecycle,
      sourceStatus: session.sourceStatus,
      incarnation: session.incarnation,
      masterVolume: session.masterVolume ?? null,
      members: session.members.map((member) => ({
        speakerId: member.speaker.id,
        status: member.status,
        individualVolume: member.individualVolume,
        outputVolume: member.outputVolume,
      })),
    };
  }

  async connectSource(node: TestNode): Promise<void> {
    await this.simControl().emitEvent(node, 'source_connected');
  }

  async disconnectSource(_page: Page, phone: TestPhone): Promise<void> {
    await this.simControl().emitEvent(nodeOf(phone), 'source_disconnected');
  }

  async setTrack(_page: Page, phone: TestPhone, song: PhoneSong): Promise<void> {
    await this.simControl().emitEvent(nodeOf(phone), 'bluetooth_track_changed', song);
  }

  async requestPairing(node: TestNode, code?: string): Promise<{ attemptId: string; code: string }> {
    const result = await this.simControl().emitEvent(node, 'bluetooth_pairing_requested', {
      ...(code ? { comparisonCode: code } : {}),
    });
    return { attemptId: result.attemptId ?? '', code: result.comparisonCode ?? code ?? '' };
  }

  async reportPairingEnded(node: TestNode, attemptId: string, outcome: 'paired' | 'failed' | 'expired'): Promise<void> {
    await this.simControl().emitEvent(node, 'bluetooth_pairing_ended', { attemptId, outcome });
  }

  nodeSession(node: TestNode): Promise<NodeSessionView> {
    return this.simControl().nodeSession(node);
  }

  async createUserGroup(): Promise<TestGroup> {
    const name = `Group ${uniqueSuffix()}`;
    const response = await (await this.admin()).post(`${API}/user-groups`, { data: { name } });
    expect(response.status(), `createUserGroup: ${await response.text()}`).toBe(201);
    return { id: ((await response.json()) as Schemas['UserGroup']).id, name };
  }

  async addMembers(group: TestGroup, users: readonly TestUser[]): Promise<void> {
    const members = this.memberSets.get(group.id) ?? new Set<string>();
    for (const user of users) {
      members.add(await this.userId(user));
    }
    this.memberSets.set(group.id, members);
    const response = await (await this.admin()).put(`${API}/user-groups/${group.id}/members`, {
      data: { userIds: [...members] },
    });
    expect(response.status(), `replaceUserGroupMembers: ${await response.text()}`).toBe(200);
  }

  async grant(options: { subject: GrantSubject; resource: GrantResource; right: GrantRight }): Promise<void> {
    const { subject, resource, right } = options;
    const [subjectPath, subjectId] =
      'user' in subject
        ? (['users', await this.userId(subject.user)] as const)
        : (['user-groups', subject.group.id] as const);
    const [itemKind, itemId] = itemOf(resource);
    const key = `${subjectPath}:${subjectId}:${itemKind}`;
    const set = this.grantSets.get(key) ?? new Map<string, boolean>();
    set.set(itemId, (set.get(itemId) ?? false) || right === 'manage');
    this.grantSets.set(key, set);
    const grants = [...set].map(([id, manage]) => ({ itemId: id, manage }));
    const response = await (await this.admin()).put(`${API}/${subjectPath}/${subjectId}/grants/${itemKind}`, {
      data: { grants },
    });
    expect(response.status(), `replace ${subjectPath} grants: ${await response.text()}`).toBe(200);
  }

  // -------------------------------------------------------------------------------------------
  // Libraries and file sessions (I6.2)
  // -------------------------------------------------------------------------------------------

  /** Libraries created through the driver, deleted again by dispose(). */
  private readonly createdLibraries: TestLibrary[] = [];
  private readonly createdFloors: string[] = [];
  /** Scratch roots hidden through libraryControls and not yet unhidden; dispose() moves them back. */
  private readonly hiddenRoots = new Set<string>();

  readonly libraryControls: LibraryControls = {
    removeFile: async (library, path) => {
      await this.controlJson('/library/files/remove', { name: scratchOf(library), path });
    },
    hideRoot: async (library) => {
      await this.controlJson('/library/folders/hide', { name: scratchOf(library) });
      this.hiddenRoots.add(scratchOf(library));
    },
  };

  async createLibrary(options?: {
    name?: string;
    source?: LibrarySource;
    published?: boolean;
    enabled?: boolean;
  }): Promise<TestLibrary> {
    const suffix = uniqueSuffix();
    const name = `${options?.name ?? 'Library'} ${suffix}`;
    const source = options?.source ?? 'scratch';
    let rootPath: string | undefined;
    let scratchName: string | undefined;
    if (source === 'server') {
      // No rootPath: the server creates the folder in its own writable storage (serverCreated).
      rootPath = undefined;
    } else if (source === 'scratch') {
      scratchName = `s${suffix}`;
      rootPath = (await this.controlJson<{ rootPath: string }>('/library/folders', { name: scratchName })).rootPath;
    } else {
      rootPath = LIBRARY_VOLUME;
    }
    const response = await (await this.admin()).post(`${API}/libraries`, {
      data: {
        name,
        kind: 'server_folder',
        ...(rootPath !== undefined ? { rootPath } : {}),
        enabled: options?.enabled ?? true,
      },
    });
    expect(response.status(), `createLibrary: ${await response.text()}`).toBe(201);
    const created = (await response.json()) as Schemas['Library'];
    const library: TestLibrary = {
      id: created.id,
      name,
      rootPath: rootPath ?? created.rootPath ?? '',
      scratchName,
      ...(source === 'server' ? { serverCreated: true } : {}),
    };
    this.createdLibraries.push(library);
    if (options?.published) {
      await this.publishLibrary(library);
    }
    return library;
  }

  async updateLibrary(
    library: TestLibrary,
    change: { name?: string; rootPath?: string; enabled?: boolean },
  ): Promise<TestLibrary> {
    const response = await (await this.admin()).patch(`${API}/libraries/${library.id}`, { data: change });
    expect(response.status(), `updateLibrary: ${await response.text()}`).toBe(200);
    const updated = ((await response.json()) as Schemas['Library']).name;
    const next: TestLibrary = { ...library, name: updated, rootPath: change.rootPath ?? library.rootPath };
    const at = this.createdLibraries.findIndex((entry) => entry.id === library.id);
    if (at >= 0) {
      this.createdLibraries[at] = next;
    }
    return next;
  }

  private async publishLibrary(library: TestLibrary): Promise<void> {
    const response = await (await this.admin()).post(`${API}/libraries/${library.id}/publish`, { data: { audienceAcknowledged: true } });
    expect(response.status(), `publishLibrary: ${await response.text()}`).toBe(200);
  }

  async deleteLibrary(library: TestLibrary): Promise<number> {
    // A server-created library is deleted with its files and needs the confirmation (FR-AUDIO-019).
    const query = library.serverCreated ? '?deleteFiles=true' : '';
    const response = await (await this.admin()).delete(`${API}/libraries/${library.id}${query}`);
    return response.status();
  }

  async listLibraries(as?: TestUser): Promise<LibraryView[]> {
    const response = await (await this.apiOfOrAdmin(as)).get(`${API}/libraries`);
    expect(response.status(), `listLibraries: ${await response.text()}`).toBe(200);
    const { items } = (await response.json()) as { items: Schemas['Library'][] };
    return items.map((item) => ({
      id: item.id,
      name: item.name,
      published: item.published,
      availability: item.availability,
      enabled: item.enabled,
    }));
  }

  async browseLibrary(
    library: TestLibrary,
    folder: readonly string[] = [],
    as?: TestUser,
  ): Promise<{ status: number; entries: readonly LibraryEntryView[] }> {
    const api = await this.apiOfOrAdmin(as);
    let folderId: string | undefined;
    for (const segment of folder) {
      const level = await this.browseOnce(api, library, folderId);
      const entry = level.entries.find((candidate) => candidate.type === 'folder' && candidate.name === segment);
      if (level.status !== 200 || !entry) {
        return { status: level.status === 200 ? 404 : level.status, entries: [] };
      }
      folderId = entry.itemId;
    }
    return this.browseOnce(api, library, folderId);
  }

  private async browseOnce(
    api: APIRequestContext,
    library: TestLibrary,
    folderId: string | undefined,
  ): Promise<{ status: number; entries: readonly LibraryEntryView[] }> {
    const query = folderId === undefined ? '' : `?folderId=${encodeURIComponent(folderId)}`;
    const response = await api.get(`${API}/libraries/${library.id}/items${query}`);
    if (response.status() !== 200) {
      return { status: response.status(), entries: [] };
    }
    const body = (await response.json()) as Schemas['LibraryFolder'];
    return {
      status: 200,
      entries: body.entries.map((entry) => ({
        itemId: entry.itemId,
        name: entry.name,
        type: entry.type,
        ...(entry.supported === undefined ? {} : { supported: entry.supported }),
        ...(entry.title === undefined ? {} : { title: entry.title }),
        ...(entry.artist === undefined ? {} : { artist: entry.artist }),
      })),
    };
  }

  private async libraryItemId(item: LibraryItemRef): Promise<string> {
    const parent = item.path.slice(0, -1);
    const name = item.path[item.path.length - 1];
    if (name === undefined) {
      throw new Error('libraryItemId needs a path with at least one name.');
    }
    const { status, entries } = await this.browseLibrary(item.library, parent);
    expect(status, `browseLibrary ${item.library.name} / ${parent.join(' / ')}`).toBe(200);
    const found = entries.find((entry) => entry.name === name);
    if (!found) {
      throw new Error(`${item.path.join(' / ')} is not in library ${item.library.name}.`);
    }
    return found.itemId;
  }

  async uploadLibraryFile(
    library: TestLibrary,
    folderId: string | undefined,
    name: string,
    bytes: Uint8Array,
    as?: TestUser,
  ): Promise<WriteResult & { readonly itemId?: string; readonly role?: string }> {
    const query = new URLSearchParams({ name });
    if (folderId !== undefined) {
      query.set('folderId', folderId);
    }
    const send = async () =>
      (await this.apiOfOrAdmin(as)).post(`${API}/libraries/${library.id}/files?${query.toString()}`, {
        data: Buffer.from(bytes),
        headers: { 'Content-Type': 'application/octet-stream' },
      });
    let response = await send();
    // The server takes four uploads at once from everybody together, tests in other workers included, and
    // asks the rest to come again (`429`, `Retry-After`).
    for (let again = 0; again < 20 && response.status() === 429; again += 1) {
      await new Promise((resolve) => setTimeout(resolve, Number(response.headers()['retry-after'] ?? 1) * 1000));
      response = await send();
    }
    const status = response.status();
    const body = (await response.json().catch(() => ({}))) as {
      itemId?: string;
      role?: string;
      error?: { code?: string };
    };
    if (status === 201) {
      return { status, itemId: body.itemId, role: body.role };
    }
    return { status, ...(body.error?.code ? { code: body.error.code } : {}) };
  }

  async createLibraryFolder(
    library: TestLibrary,
    parentFolderId: string | undefined,
    name: string,
    as?: TestUser,
  ): Promise<WriteResult & { readonly itemId?: string }> {
    const response = await (await this.apiOfOrAdmin(as)).post(`${API}/libraries/${library.id}/folders`, {
      data: { parentFolderId: parentFolderId ?? null, name },
    });
    const status = response.status();
    const body = (await response.json().catch(() => ({}))) as { itemId?: string; error?: { code?: string } };
    if (status === 201) {
      return { status, itemId: body.itemId };
    }
    return { status, ...(body.error?.code ? { code: body.error.code } : {}) };
  }

  async deleteLibraryItem(library: TestLibrary, itemId: string, as?: TestUser): Promise<WriteResult> {
    const response = await (await this.apiOfOrAdmin(as)).delete(`${API}/libraries/${library.id}/items/${itemId}`);
    const status = response.status();
    if (status === 204) {
      return { status };
    }
    const code = ((await response.json().catch(() => ({}))) as { error?: { code?: string } }).error?.code;
    return { status, ...(code ? { code } : {}) };
  }

  private async apiOfOrAdmin(as?: TestUser): Promise<APIRequestContext> {
    return as ? this.apiOf(as) : this.admin();
  }

  private async startFile(as: TestUser | undefined, target: PlaybackTarget, item: LibraryItemRef): Promise<TestPlayback> {
    const itemId = await this.libraryItemId(item);
    const targetId =
      target.kind === 'speaker' ? target.speakerId : target.kind === 'room' ? target.room.id : target.group.id;
    const response = await (await this.apiOfOrAdmin(as)).post(`${API}/playback/sessions`, {
      data: { target: { kind: target.kind, id: targetId }, source: { kind: 'file', libraryId: item.library.id, itemId } },
    });
    expect(response.status(), `startPlayback (file): ${await response.text()}`).toBe(201);
    const session = (await response.json()) as Schemas['PlaybackSession'];
    const playback: TestPlayback = { id: session.id, incarnation: session.incarnation };
    // The queue is readable once the session is active (a session still starting answers 409).
    await expect
      .poll(async () => (await (await this.apiOfOrAdmin(as)).get(`${API}/playback/sessions/${playback.id}/queue`)).status(), {
        message: 'the queue of the file session is readable',
        timeout: 15_000,
      })
      .toBe(200);
    return playback;
  }

  startFilePlayback(target: PlaybackTarget, item: LibraryItemRef): Promise<TestPlayback> {
    return this.startFile(undefined, target, item);
  }

  startFilePlaybackAs(user: TestUser, target: PlaybackTarget, item: LibraryItemRef): Promise<TestPlayback> {
    return this.startFile(user, target, item);
  }

  /** The current incarnation of a session, read as the worker administrator. */
  private async currentIncarnation(playback: TestPlayback): Promise<number> {
    const response = await (await this.admin()).get(`${API}/playback/sessions/${playback.id}`);
    expect(response.status(), `getPlaybackSession: ${await response.text()}`).toBe(200);
    return ((await response.json()) as Schemas['PlaybackSession']).incarnation;
  }

  private async sessionControl(playback: TestPlayback, action: 'next', as?: TestUser): Promise<number> {
    const incarnation = await this.currentIncarnation(playback);
    const response = await (await this.apiOfOrAdmin(as)).post(`${API}/playback/sessions/${playback.id}/${action}`, {
      data: { incarnation },
    });
    return response.status();
  }

  nextQueueItem(playback: TestPlayback, as?: TestUser): Promise<number> {
    return this.sessionControl(playback, 'next', as);
  }

  async getQueue(playback: TestPlayback, as?: TestUser): Promise<QueueView> {
    const response = await (await this.apiOfOrAdmin(as)).get(`${API}/playback/sessions/${playback.id}/queue`);
    expect(response.status(), `getQueue: ${await response.text()}`).toBe(200);
    const queue = (await response.json()) as Schemas['Queue'];
    return {
      incarnation: queue.incarnation,
      queueRevision: queue.queueRevision,
      currentPosition: queue.currentPosition,
      shuffle: queue.shuffle,
      items: queue.items.map((item) => ({
        position: item.position,
        libraryId: item.libraryId,
        itemId: item.itemId,
        fileName: item.fileName,
      })),
    };
  }

  async editQueue(
    playback: TestPlayback,
    edit: QueueEditOp,
    options?: { as?: TestUser; binding?: QueueEditBinding },
  ): Promise<WriteResult> {
    return this.editQueueOnce(playback, edit, options, false);
  }

  private async editQueueOnce(
    playback: TestPlayback,
    edit: QueueEditOp,
    options: { as?: TestUser; binding?: QueueEditBinding } | undefined,
    retried: boolean,
  ): Promise<WriteResult> {
    const current = await this.getQueue(playback, options?.as);
    const body = {
      incarnation: options?.binding?.incarnation ?? current.incarnation,
      queueRevision: options?.binding?.queueRevision ?? current.queueRevision,
      edit:
        edit.op === 'append'
          ? { op: 'append', libraryId: edit.item.library.id, itemId: await this.libraryItemId(edit.item) }
          : edit,
    };
    const response = await (await this.apiOfOrAdmin(options?.as)).post(`${API}/playback/sessions/${playback.id}/queue`, {
      data: body,
    });
    const status = response.status();
    if (status === 200) {
      return { status };
    }
    const code = ((await response.json().catch(() => ({}))) as { error?: { code?: string } }).error?.code;
    // Without a pinned binding the caller wants the edit applied: a file session raises its
    // incarnation once when its source connects after the start, so an edit read just before
    // that answers 409 stale_*; re-read and send once more, as a client does (QU-4).
    if (!options?.binding && !retried && (code === 'stale_incarnation' || code === 'stale_queue_revision')) {
      return this.editQueueOnce(playback, edit, options, true);
    }
    return { status, ...(code ? { code } : {}) };
  }

  /** Posts JSON to the stack-control sidecar and expects success. */
  private async controlJson<T = Record<string, unknown>>(path: string, data: Record<string, unknown>): Promise<T> {
    const api = await playwrightRequest.newContext();
    try {
      const response = await api.post(`${requiredEnv('MOTIF_INTEGRATION_CONTROL_URL')}${path}`, { data });
      const text = await response.text();
      expect(response.ok(), `control ${path}: ${response.status()} ${text}`).toBe(true);
      return JSON.parse(text) as T;
    } finally {
      await api.dispose();
    }
  }

  private sim?: SimControl;

  private simControl(): SimControl {
    this.sim ??= new SimControl();
    return this.sim;
  }

  createNode(options?: { outputs?: readonly NodeOutput[]; bluetooth?: boolean }): Promise<TestNode> {
    return this.simControl().createNode(
      options && { outputs: options.outputs ? [...options.outputs] : undefined, bluetooth: options.bluetooth },
    );
  }

  pairingCode(node: TestNode): Promise<string> {
    return this.simControl().pairingCode(node);
  }

  fingerprint(node: TestNode): Promise<string> {
    return this.simControl().fingerprint(node);
  }

  async pendingSpeaker(admin: TestUser, node: TestNode): Promise<PendingNode> {
    return findPending(() => this.apiOf(admin), node);
  }

  async adoptNode(
    admin: TestUser,
    node: TestNode,
    options: { name: string; room?: TestRoom },
  ): Promise<TestSpeaker> {
    const api = (): Promise<APIRequestContext> => this.apiOf(admin);
    const pending = await findPending(api, node);
    const code = await this.simControl().pairingCode(node);
    return adoptPending(api, node, pending, code, { name: options.name, roomId: options.room?.id });
  }

  goOffline(node: TestNode): Promise<void> {
    return this.simControl().lifecycle(node, 'offline');
  }

  comeOnline(node: TestNode): Promise<void> {
    return this.simControl().lifecycle(node, 'online');
  }

  async waitOnline(speaker: TestSpeaker): Promise<void> {
    await waitSpeakerOnline(() => this.admin(), speaker, true);
  }

  async waitOffline(speaker: TestSpeaker): Promise<void> {
    await waitSpeakerOnline(() => this.admin(), speaker, false);
  }

  setFault(node: TestNode, operationId: string, fault: SimFault): Promise<void> {
    return this.simControl().setFault(node, operationId, fault);
  }

  submitLog(node: TestNode, text: string): Promise<void> {
    return this.simControl().submitLog(node, text);
  }

  async openSignedOut(page: Page): Promise<void> {
    await page.goto('/');
    await expect(page.locator('main')).toBeVisible();
  }

  async signIn(page: Page, user: TestUser): Promise<void> {
    await page.goto('/signin');
    // By name and type, not by label: the page is in the browser's language (the German visual case).
    const username = page.locator('input[name="username"]');
    await expect(username).toBeVisible();
    await username.fill(user.username);
    await page.locator('input[name="password"]').fill(user.password);
    await page.locator('form button[type="submit"]').click();
    const shell = (await appLanguage(page)) === 'de' ? deShell : enShell;
    await expect(page.getByRole('navigation', { name: shell['shell.nav.label'] })).toBeVisible();
  }

  async waitUntilReady(): Promise<void> {
    const api = await this.newApi();
    try {
      await expect
        .poll(
          // A restarted server container runs before it listens, so a refused connection counts as
          // not ready yet (expect.poll does not retry a callback that throws).
          async () =>
            api
              .get(`${API}/health/ready`, { timeout: 5_000 })
              .then((response) => response.status())
              .catch((error: unknown) => `no answer: ${error instanceof Error ? error.message.split('\n')[0] : String(error)}`),
          { message: 'server ready', timeout: 60_000 },
        )
        .toBe(200);
    } finally {
      await api.dispose();
    }
  }

  private async control(path: string): Promise<void> {
    const api = await playwrightRequest.newContext();
    try {
      const response = await api.post(`${requiredEnv('MOTIF_INTEGRATION_CONTROL_URL')}${path}`);
      expect(response.ok(), `control ${path}`).toBe(true);
    } finally {
      await api.dispose();
    }
  }

  async dispose(): Promise<void> {
    try {
      if (this.databaseStopped) {
        // A test that timed out never ran its finally: start the database and wait for the
        // server, so the next test does not meet a server that is not ready.
        await this.stack.startDatabase();
        await this.waitUntilReady();
      }
    } finally {
      await this.disposeClients();
    }
  }

  private async disposeClients(): Promise<void> {
    if (this.spotifyUsed) {
      const removed = await (await this.admin()).delete(`${API}/spotify/key`);
      expect(removed.ok(), `deleteSpotifyKey: ${removed.status()}`).toBe(true);
    }
    await this.sim?.dispose();
    // Libraries are global on the stack: move hidden roots back and delete what the test created, so
    // later tests do not see it (a library a queue still uses answers 409 and stays).
    for (const name of this.hiddenRoots) {
      await this.controlJson('/library/folders/unhide', { name }).catch(() => undefined);
    }
    for (const library of this.createdLibraries.splice(0)) {
      await this.deleteLibrary(library).catch(() => undefined);
    }
    for (const id of this.createdFloors.splice(0)) {
      await (await this.admin()).delete(`${API}/floors/${id}`).catch(() => undefined);
    }
    for (const session of this.sessions.values()) {
      await session.dispose();
    }
    for (const api of this.sessionApis) {
      await api.dispose();
    }
  }
}
