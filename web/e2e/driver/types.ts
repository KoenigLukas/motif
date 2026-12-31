import type { Page } from '@playwright/test';
import type { components } from '../../src/api/generated/app-api';

export type DriverRole = 'standard' | 'admin';

export interface TestUser {
  readonly username: string;
  readonly password: string;
  readonly role: DriverRole;
}

/** Controls that exist only against the real stack (database and server restarts). */
export interface StackControls {
  stopDatabase(): Promise<void>;
  startDatabase(): Promise<void>;
  restartServer(): Promise<void>;
}

/** A user group created through the driver. */
export interface TestGroup {
  readonly id: components['schemas']['UserGroup']['id'];
  readonly name: string;
}

/** A room created through the driver. */
export interface TestRoom {
  readonly id: components['schemas']['Room']['id'];
  readonly name: string;
}

/** A floor of the house created through the driver. */
export interface TestFloor {
  readonly id: components['schemas']['Floor']['id'];
  readonly name: string;
}

/** A speaker group created through the driver. */
export interface TestSpeakerGroup {
  readonly id: components['schemas']['SpeakerGroup']['id'];
  readonly name: string;
}

/** A playback session started through the driver (not an auth session). */
export interface TestPlayback {
  readonly id: string;
  readonly incarnation: number;
}

export type PlaybackTarget =
  | { kind: 'speaker'; speakerId: string }
  | { kind: 'room'; room: TestRoom }
  | { kind: 'speakerGroup'; group: TestSpeakerGroup };

/** What a node-sim node holds for its session (contracts/node-sim.md, "Read state"). */
export interface NodeSessionView {
  /** The local session, or null while the node is idle. */
  readonly session: {
    readonly sessionId: string;
    readonly state: string;
    readonly role: string;
    readonly muted: boolean;
    /** The pairing attempt the node emitted; `result` is empty until answerBluetoothPairing reached the node. */
    readonly pairing?: { readonly attemptId: string; readonly code: string; readonly result?: 'accepted' | 'declined' | 'ended' | 'replaced' | '' };
  } | null;
  /** The Node API operations the node received, oldest first. */
  readonly received: readonly { readonly operation: string; readonly status: number }[];
}

/** The parts of a playback session the tests assert on (getPlaybackSession). */
export interface PlaybackSessionView {
  readonly lifecycle: string;
  readonly sourceStatus: string;
  readonly incarnation: number;
  readonly masterVolume: number | null;
  readonly members: readonly { readonly speakerId: string; readonly status: string; readonly individualVolume: number; readonly outputVolume: number }[];
}

/** The phone of a Bluetooth session: the mock finds it by the session, the stack by the capture node. */
export interface TestPhone {
  readonly sessionId: string;
  readonly node: TestNode | undefined;
}

export type PhoneSong = components['schemas']['BluetoothTrack'];

/** An extra server-side sign-in session of a user, with its own cookies. */
export interface TestSession {
  readonly id: components['schemas']['AuthSession']['id'];
}

export interface NodeOutput {
  readonly id: string;
  readonly name: string;
}

/** A simulated node created through the driver (node-sim, stack only). */
export interface TestNode {
  readonly simId: string;
  /** The node identity (key fingerprint) that node setup and the pending list show. */
  readonly identity: string;
  readonly outputs: readonly NodeOutput[];
}

/** The pending-speaker row of a node. */
export interface PendingNode {
  readonly id: string;
  readonly placeholderName: string;
}

/** An adopted speaker with the node behind it. */
export interface TestSpeaker {
  readonly id: string;
  readonly name: string;
  readonly node: TestNode;
}

/** A device the fake Spotify offers to a Spotify app: the receiver of a visible speaker or room. */
export interface FakeSpotifyDevice {
  readonly name: string;
  readonly signedIn: boolean;
  readonly status: string;
}

/** The phones of the stack's fake Spotify (stack only). */
export interface FakeSpotify {
  /** The device of that name, or undefined while no receiver of it runs. */
  device(name: string): Promise<FakeSpotifyDevice | undefined>;
  /** A phone of the account chooses the device, paused at the account's song. */
  connect(name: string, account: 'A' | 'B'): Promise<void>;
  play(name: string): Promise<void>;
}

/** A node-sim fault rule (contracts/node-sim.md, "Faults a test can inject"). */
export interface SimFault {
  readonly kind: string;
  readonly code?: string;
  readonly delayMs?: number;
  readonly sticky?: boolean;
}

/** A library created through the driver (createLibrary). */
export interface TestLibrary {
  readonly id: string;
  /** The run-unique name the screens show. */
  readonly name: string;
  /** The root path inside the server container. */
  readonly rootPath: string;
  /** The scratch folder under the library volume (stack control), for `scratch` libraries. */
  readonly scratchName?: string;
  /** True for a library the server created in its own writable storage (source 'server'): deleted with its files. */
  readonly serverCreated?: boolean;
}

/** What a library is made of: a scratch album the test may change, or a shared read-only fixture. */
export type LibrarySource = 'scratch' | 'big' | 'server';

/** A file or folder of a library by the names from its root, e.g. `['All tracks', 'Track 001.wav']`. */
export interface LibraryItemRef {
  readonly library: TestLibrary;
  readonly path: readonly string[];
}

/** One entry of a browsed folder. */
export interface LibraryEntryView {
  readonly itemId: string;
  readonly name: string;
  readonly type: 'folder' | 'file';
  readonly supported?: boolean;
  /** Files only: the title and artist tags the server read (D-228). */
  readonly title?: string;
  readonly artist?: string;
}

/** A library as a reader or administrator lists it (listLibraries). */
export interface LibraryView {
  readonly id: string;
  readonly name: string;
  readonly published: boolean;
  readonly availability: string;
  /** Administrators only. */
  readonly enabled?: boolean;
}

/** The queue of a file session (getQueue). */
export interface QueueView {
  readonly incarnation: number;
  readonly queueRevision: number;
  readonly currentPosition: number;
  readonly shuffle: boolean;
  readonly items: readonly {
    readonly position: number;
    readonly libraryId: string;
    readonly itemId: string;
    readonly fileName: string;
  }[];
}

/** One queue edit (editQueue); an append names the item by its path in a library. */
export type QueueEditOp =
  | { op: 'append'; item: LibraryItemRef }
  | { op: 'move'; fromPosition: number; toPosition: number }
  | { op: 'remove'; position: number }
  | { op: 'shuffle'; enabled?: boolean };

/** Binds an edit to values other than the current ones, to provoke `stale_*` answers. */
export interface QueueEditBinding {
  readonly queueRevision?: number;
  readonly incarnation?: number;
}

/** An answer to a write the test may expect to be refused: the status and the error code, if any. */
export interface WriteResult {
  readonly status: number;
  readonly code?: string;
}

/** Changes to the library volume that only exist on the stack (stack-control sidecar, I6.1). */
export interface LibraryControls {
  /** Deletes one file of a scratch library; `path` is relative to its root, e.g. `02-second.wav` or `Extras/05-bonus.wav`. */
  removeFile(library: TestLibrary, path: string): Promise<void>;
  /** Moves the scratch root away, so the library turns unavailable. */
  hideRoot(library: TestLibrary): Promise<void>;
}

export type GrantSubject = { user: TestUser } | { group: TestGroup };
export type GrantResource =
  | { speakerId: string }
  | { room: TestRoom }
  | { speakerGroup: TestSpeakerGroup }
  | { library: TestLibrary };
export type GrantRight = 'use' | 'manage';

/** Where a minted link is opened. The mock store lives in the page, so the mock needs it. */
export interface LinkOptions {
  /** A page already loaded in the mock (any mocked route); ignored on the stack. */
  page?: Page;
}

/**
 * How integrated tests create their data and sign in. A mock and a stack implementation exist
 * (docs/integration.md, "Terms"); specs never call mock controls or server internals directly.
 */
export interface Driver {
  readonly kind: 'mock' | 'stack';
  /** The first administrator of the run. */
  firstAdmin(): TestUser;
  /** Creates a user with run-unique credentials; an administrator is promoted by the first administrator. */
  createUser(options?: { role?: DriverRole }): Promise<TestUser>;
  /** Issues a single-use signup link (createInvitation). */
  createInvitation(admin: TestUser, options?: LinkOptions): Promise<string>;
  /** Issues a password recovery link for a standard user (issueRecoveryLink). */
  issueRecoveryLink(admin: TestUser, user: TestUser, options?: LinkOptions): Promise<string>;
  /** Signs the user in `count` more times through separate API contexts. */
  openSessions(user: TestUser, count: number): Promise<TestSession[]>;
  /**
   * Adds a floor with a run-unique name on top of the house (createFloor). Everyone who sees one of its rooms sees it,
   * and administrators always do, so it is deleted again when the driver is disposed (best effort).
   */
  createFloor(options: { name: string }): Promise<TestFloor>;
  /** Creates a room with a run-unique name (createRoom); `name` is the readable part of the name. */
  createRoom(options?: { name?: string; floor?: TestFloor }): Promise<TestRoom>;
  /** Renames a room (updateRoom); returns the room with its new name. */
  renameRoom(room: TestRoom, name: string): Promise<TestRoom>;
  /** Deletes a room (deleteRoom); the speakers stay. */
  deleteRoom(room: TestRoom): Promise<void>;
  /** Creates a speaker group with a run-unique name from the given speakers (createSpeakerGroup). */
  createSpeakerGroup(options: { name?: string; description?: string; speakerIds: readonly string[] }): Promise<TestSpeakerGroup>;
  /** Changes a speaker group (updateSpeakerGroup); returns the group with its name. */
  updateSpeakerGroup(
    group: TestSpeakerGroup,
    change: { name?: string; description?: string; addSpeakerIds?: readonly string[]; removeSpeakerIds?: readonly string[] },
  ): Promise<TestSpeakerGroup>;
  /** Deletes a speaker group (deleteSpeakerGroup); the speakers stay. */
  deleteSpeakerGroup(group: TestSpeakerGroup): Promise<void>;
  /** Creates a user group with a run-unique name (createUserGroup). */
  createUserGroup(): Promise<TestGroup>;
  /** Adds users to a group, keeping earlier members (replaceUserGroupMembers). */
  addMembers(group: TestGroup, users: readonly TestUser[]): Promise<void>;
  /** Sets a speaker's saved volume (updateSpeaker) and audio output (selectSpeakerOutput). */
  configureSpeaker(speakerId: string, settings: { savedVolume: number; outputId: string }): Promise<void>;
  /** Removes a speaker (removeSpeaker). */
  removeSpeaker(speakerId: string): Promise<void>;
  /** Starts a Bluetooth session on a target as the worker administrator (startPlayback). */
  startPlayback(target: PlaybackTarget): Promise<TestPlayback>;
  /** Stops a session (stopPlayback); resolves with the HTTP status the server answered. */
  stopPlayback(playback: TestPlayback): Promise<number>;
  /** Makes the node report that a phone is connected to its Bluetooth session (node-sim `source_connected`). */
  connectSource(node: TestNode): Promise<void>;
  /** The phone of a session goes away (mock: in `page`; stack: node-sim `source_disconnected`). */
  disconnectSource(page: Page, phone: TestPhone): Promise<void>;
  /**
   * The connected phone of a session plays another song (mock: in `page`; stack: node-sim
   * `bluetooth_track_changed`). An empty `song` means the phone names none.
   */
  setTrack(page: Page, phone: TestPhone, song: PhoneSong): Promise<void>;
  /**
   * Makes the node report a Bluetooth pairing request (node-sim `bluetooth_pairing_requested`) with
   * the given comparison code (default: the node picks one). Resolves with the attempt it created.
   */
  requestPairing(node: TestNode, code?: string): Promise<{ attemptId: string; code: string }>;
  /** Makes the node report that a pairing attempt ended (node-sim `bluetooth_pairing_ended`). */
  reportPairingEnded(node: TestNode, attemptId: string, outcome: 'paired' | 'failed' | 'expired'): Promise<void>;
  /** Reads what the node holds for its session, for assertions about what reached it. */
  nodeSession(node: TestNode): Promise<NodeSessionView>;
  /** Starts a Bluetooth session as a given user (startPlayback with that user's own sign-in). */
  startPlaybackAs(user: TestUser, target: PlaybackTarget): Promise<TestPlayback>;
  /** Stops a session as a given user (stopPlayback); resolves with the HTTP status. */
  stopPlaybackAs(user: TestUser, playback: TestPlayback): Promise<number>;
  /** Reads a session as the worker administrator (getPlaybackSession). */
  getPlaybackSession(playback: TestPlayback): Promise<PlaybackSessionView>;
  /**
   * Adds a grant for a user or group on a speaker or room. `manage` implies Use (D-014).
   * The server replaces a whole grant set, so the driver keeps the sets it wrote: grant through
   * the driver only, for subjects the test created.
   */
  grant(options: { subject: GrantSubject; resource: GrantResource; right: GrantRight }): Promise<void>;
  /**
   * Creates a library as the worker administrator (createLibrary) with a run-unique name (`name` is
   * the readable part). `source` defaults to a new `scratch` album (the stack control creates its
   * folder); `big` is the volume root (its folder `All tracks` has 500 entries); `server` sends no root, so the server creates a writable folder in
   * its own storage (needed for uploads; deleted with its files). It is unpublished unless `published`, and deleted again when the
   * driver is disposed (best effort). Stack only.
   */
  createLibrary(options?: {
    name?: string;
    source?: LibrarySource;
    published?: boolean;
    enabled?: boolean;
  }): Promise<TestLibrary>;
  /** Changes a library (updateLibrary); returns it with its new name. */
  updateLibrary(library: TestLibrary, change: { name?: string; rootPath?: string; enabled?: boolean }): Promise<TestLibrary>;
  /** Deletes a library (deleteLibrary); resolves with the HTTP status (204, or 409 while a queue uses it). */
  deleteLibrary(library: TestLibrary): Promise<number>;
  /** Lists the libraries as the user (default: the worker administrator) sees them (listLibraries). */
  listLibraries(as?: TestUser): Promise<LibraryView[]>;
  /** Browses a folder of a library by names from the root (browseLibrary) as the user (default: the worker administrator); the status is 200 or the refusal. */
  browseLibrary(
    library: TestLibrary,
    folder?: readonly string[],
    as?: TestUser,
  ): Promise<{ status: number; entries: readonly LibraryEntryView[] }>;
  /**
   * Uploads one file (uploadLibraryFile) as the user (default: the worker administrator) into the
   * folder with the given item ID (omitted: the library root). A refusal is returned, not thrown;
   * a success carries the new `itemId` and `role`. Stack only.
   */
  uploadLibraryFile(
    library: TestLibrary,
    folderId: string | undefined,
    name: string,
    bytes: Uint8Array,
    as?: TestUser,
  ): Promise<WriteResult & { readonly itemId?: string; readonly role?: string }>;
  /**
   * Creates a folder (createLibraryFolder) in the folder with the given item ID (omitted: the
   * library root) as the user (default: the worker administrator); returns the new folder's item ID
   * on success. Stack only.
   */
  createLibraryFolder(
    library: TestLibrary,
    parentFolderId: string | undefined,
    name: string,
    as?: TestUser,
  ): Promise<WriteResult & { readonly itemId?: string }>;
  /** Deletes a file or empty folder (deleteLibraryItem) as the user (default: the worker administrator). Stack only. */
  deleteLibraryItem(library: TestLibrary, itemId: string, as?: TestUser): Promise<WriteResult>;
  /** Starts a file session on a target as the worker administrator (startPlayback, file source) and waits until its queue is readable. */
  startFilePlayback(target: PlaybackTarget, item: LibraryItemRef): Promise<TestPlayback>;
  /** Starts a file session as a given user (the user needs Use on the target). */
  startFilePlaybackAs(user: TestUser, target: PlaybackTarget, item: LibraryItemRef): Promise<TestPlayback>;
  /** Moves a file session to the next queue item (nextQueueItem, with the current incarnation); resolves with the HTTP status. */
  nextQueueItem(playback: TestPlayback, as?: TestUser): Promise<number>;
  /** Reads the queue of a file session as the user (default: the worker administrator) (getQueue). */
  getQueue(playback: TestPlayback, as?: TestUser): Promise<QueueView>;
  /**
   * Applies one queue edit (editQueue) as the user (default: the worker administrator), bound to the
   * current incarnation and queue revision unless `binding` says otherwise. A refusal is returned, not thrown.
   */
  editQueue(playback: TestPlayback, edit: QueueEditOp, options?: { as?: TestUser; binding?: QueueEditBinding }): Promise<WriteResult>;
  /** Changes to the library volume (stack only). */
  readonly libraryControls: LibraryControls;
  /** Creates a simulated node (node-sim); stack only. Nodes are never shared between tests. */
  createNode(options?: { outputs?: readonly NodeOutput[]; bluetooth?: boolean }): Promise<TestNode>;
  /** The pairing code the node shows (waits until it shows one). */
  pairingCode(node: TestNode): Promise<string>;
  /** The node identity fingerprint node setup shows. */
  fingerprint(node: TestNode): Promise<string>;
  /** Waits until the server lists the node as pending with a pairing code, and returns its row. */
  pendingSpeaker(admin: TestUser, node: TestNode): Promise<PendingNode>;
  /** Adopts the node through the App API with its real pairing code. Does not wait for online. */
  adoptNode(admin: TestUser, node: TestNode, options: { name: string; room?: TestRoom }): Promise<TestSpeaker>;
  /** Stops the node's heartbeats and closes its Node API listener. */
  goOffline(node: TestNode): Promise<void>;
  /** Resumes the node's heartbeats and listener. */
  comeOnline(node: TestNode): Promise<void>;
  /** Polls the App API until the server reports the speaker online. */
  waitOnline(speaker: TestSpeaker): Promise<void>;
  /** Polls the App API until the server reports the speaker offline (short offline timeout on the stack). */
  waitOffline(speaker: TestSpeaker): Promise<void>;
  /** Sets a fault rule on one operationId of the node. */
  setFault(node: TestNode, operationId: string, fault: SimFault): Promise<void>;
  /** Adds one line to the node's own log (uploaded with the next heartbeat). */
  submitLog(node: TestNode, text: string): Promise<void>;
  /** Opens the app at `/` with nobody signed in. */
  openSignedOut(page: Page): Promise<void>;
  /** Opens the sign-in page and signs the user in through the UI. */
  signIn(page: Page, user: TestUser): Promise<void>;
  /** Resolves when the server reports ready (getReadiness). */
  waitUntilReady(): Promise<void>;
  readonly stack: StackControls;
  /**
   * The fake Spotify of the stack. Its key and receivers are shared by the whole run, so the driver removes the
   * key (deleteSpotifyKey) when it is disposed. Stack only.
   */
  fakeSpotify(): FakeSpotify;
}
