import { expect, type Page } from '@playwright/test';
import { gotoMocked, submitSignIn } from '../helpers';
import { callMock } from '../live';
import type {
  Driver,
  FakeSpotify,
  DriverRole,
  LibraryControls,
  LibraryEntryView,
  LibraryView,
  LinkOptions,
  NodeSessionView,
  PhoneSong,
  PlaybackSessionView,
  QueueView,
  StackControls,
  TestFloor,
  TestGroup,
  TestLibrary,
  TestPhone,
  TestPlayback,
  TestRoom,
  TestSpeakerGroup,
  TestSession,
  TestUser,
  WriteResult,
} from './types';

/*
 * Mapping of the driver methods to the mock (CON-APP-003). The mock store lives in the page and
 * starts from a named scenario on every load, so it can only offer what its scenarios seed:
 *   firstAdmin / createUser      -> the signed-out scenario: Lena (administrator), Anna (standard), password `pass`.
 *   createInvitation             -> window.__MOTIF_MOCK__.mintSignupLink() in a loaded page (pass `page`).
 *   issueRecoveryLink            -> window.__MOTIF_MOCK__.mintRecoveryLink(username) in a loaded page (pass `page`).
 *   setTrack, disconnectSource   -> the controls of the loaded page, on the seeded session named by `phone`.
 *   openSessions, createFloor, createRoom, createUserGroup,
 *   addMembers, grant            -> not supported: the mock cannot create data. Use the scenario that
 *                                   seeds it (`two-admins`, `two-sessions`, `invitations`, `profile-rights`,
 *                                   the C2 and C3 speaker scenarios) and keep the test mock-only.
 */

function unavailable(name: string): never {
  throw new Error(
    `stack.${name}() is unavailable in the mock: tag the test @integrated and run it in the integrated project.`,
  );
}

function unsupported(method: string): never {
  throw new Error(
    `driver.${method}() is not supported on the mock: keep this test mock-only or use a seeded scenario ` +
      `(two-admins, two-sessions, invitations, profile-rights); see the mapping at the top of e2e/driver/mock.ts.`,
  );
}

const NO_STACK: StackControls = {
  stopDatabase: () => unavailable('stopDatabase'),
  startDatabase: () => unavailable('startDatabase'),
  restartServer: () => unavailable('restartServer'),
};

async function mintInPage(
  method: 'createInvitation' | 'issueRecoveryLink',
  options: LinkOptions | undefined,
  username?: string,
): Promise<string> {
  if (!options?.page) {
    throw new Error(
      `driver.${method}() on the mock needs { page }: the mock store lives in the page (see openMintedLink).`,
    );
  }
  const link = await options.page.evaluate(
    ({ signup, name }) => {
      const mock = window.__MOTIF_MOCK__;
      return signup ? mock?.mintSignupLink() : mock?.mintRecoveryLink(name ?? 'Anna');
    },
    { signup: method === 'createInvitation', name: username },
  );
  if (!link) {
    throw new Error(`The mock minted no link for ${method}.`);
  }
  return link;
}

/**
 * Maps to the mock's signed-out scenario, which knows Anna (standard user) and Lena (administrator),
 * both with the password `pass`. The mock cannot create further accounts, so createUser returns
 * those fixed users (not run-unique).
 */
export class MockDriver implements Driver {
  readonly kind = 'mock' as const;
  readonly stack = NO_STACK;
  fakeSpotify(): FakeSpotify {
    return unsupported('fakeSpotify');
  }

  readonly libraryControls: LibraryControls = {
    removeFile: () => unsupported('libraryControls.removeFile'),
    hideRoot: () => unsupported('libraryControls.hideRoot'),
  };

  firstAdmin(): TestUser {
    return { username: 'lena', password: 'pass', role: 'admin' };
  }

  createUser(options?: { role?: DriverRole }): Promise<TestUser> {
    if (options?.role === 'admin') {
      return Promise.resolve(this.firstAdmin());
    }
    return Promise.resolve({ username: 'anna', password: 'pass', role: 'standard' });
  }

  createInvitation(_admin: TestUser, options?: LinkOptions): Promise<string> {
    return mintInPage('createInvitation', options);
  }

  issueRecoveryLink(_admin: TestUser, user: TestUser, options?: LinkOptions): Promise<string> {
    return mintInPage('issueRecoveryLink', options, user.username);
  }

  openSessions(): Promise<TestSession[]> {
    return unsupported('openSessions');
  }

  createFloor(): Promise<TestFloor> {
    return unsupported('createFloor');
  }

  createRoom(): Promise<TestRoom> {
    return unsupported('createRoom');
  }

  renameRoom(): Promise<TestRoom> {
    return unsupported('renameRoom');
  }

  deleteRoom(): Promise<void> {
    return unsupported('deleteRoom');
  }

  createSpeakerGroup(): Promise<TestSpeakerGroup> {
    return unsupported('createSpeakerGroup');
  }

  updateSpeakerGroup(): Promise<TestSpeakerGroup> {
    return unsupported('updateSpeakerGroup');
  }

  deleteSpeakerGroup(): Promise<void> {
    return unsupported('deleteSpeakerGroup');
  }

  createUserGroup(): Promise<TestGroup> {
    return unsupported('createUserGroup');
  }

  addMembers(): Promise<void> {
    return unsupported('addMembers');
  }

  configureSpeaker(): Promise<void> {
    return unsupported('configureSpeaker');
  }

  removeSpeaker(): Promise<void> {
    return unsupported('removeSpeaker');
  }

  startPlayback(): Promise<TestPlayback> {
    return unsupported('startPlayback');
  }

  stopPlayback(): Promise<number> {
    return unsupported('stopPlayback');
  }

  connectSource(): Promise<void> {
    return unsupported('connectSource');
  }

  disconnectSource(page: Page, phone: TestPhone): Promise<void> {
    return callMock(page, 'setSessionState', phone.sessionId, { sourceStatus: 'reconnect_wait' });
  }

  setTrack(page: Page, phone: TestPhone, song: PhoneSong): Promise<void> {
    return callMock(page, 'setBluetoothTrack', phone.sessionId, song);
  }

  requestPairing(): Promise<{ attemptId: string; code: string }> {
    return unsupported('requestPairing');
  }

  reportPairingEnded(): Promise<void> {
    return unsupported('reportPairingEnded');
  }

  nodeSession(): Promise<NodeSessionView> {
    return unsupported('nodeSession');
  }

  startPlaybackAs(): Promise<TestPlayback> {
    return unsupported('startPlaybackAs');
  }

  stopPlaybackAs(): Promise<number> {
    return unsupported('stopPlaybackAs');
  }

  getPlaybackSession(): Promise<PlaybackSessionView> {
    return unsupported('getPlaybackSession');
  }

  createLibrary(): Promise<TestLibrary> {
    return unsupported('createLibrary');
  }

  updateLibrary(): Promise<TestLibrary> {
    return unsupported('updateLibrary');
  }

  deleteLibrary(): Promise<number> {
    return unsupported('deleteLibrary');
  }

  listLibraries(): Promise<LibraryView[]> {
    return unsupported('listLibraries');
  }

  browseLibrary(): Promise<{ status: number; entries: readonly LibraryEntryView[] }> {
    return unsupported('browseLibrary');
  }

  uploadLibraryFile(): Promise<WriteResult & { readonly itemId?: string; readonly role?: string }> {
    return unsupported('uploadLibraryFile');
  }

  createLibraryFolder(): Promise<WriteResult & { readonly itemId?: string }> {
    return unsupported('createLibraryFolder');
  }

  deleteLibraryItem(): Promise<WriteResult> {
    return unsupported('deleteLibraryItem');
  }

  startFilePlayback(): Promise<TestPlayback> {
    return unsupported('startFilePlayback');
  }

  startFilePlaybackAs(): Promise<TestPlayback> {
    return unsupported('startFilePlaybackAs');
  }

  nextQueueItem(): Promise<number> {
    return unsupported('nextQueueItem');
  }

  getQueue(): Promise<QueueView> {
    return unsupported('getQueue');
  }

  editQueue(): Promise<WriteResult> {
    return unsupported('editQueue');
  }

  grant(): Promise<void> {
    return unsupported('grant');
  }

  createNode(): Promise<never> {
    return unsupported('createNode');
  }

  pairingCode(): Promise<never> {
    return unsupported('pairingCode');
  }

  fingerprint(): Promise<never> {
    return unsupported('fingerprint');
  }

  pendingSpeaker(): Promise<never> {
    return unsupported('pendingSpeaker');
  }

  adoptNode(): Promise<never> {
    return unsupported('adoptNode');
  }

  goOffline(): Promise<void> {
    return unsupported('goOffline');
  }

  comeOnline(): Promise<void> {
    return unsupported('comeOnline');
  }

  waitOnline(): Promise<void> {
    return unsupported('waitOnline');
  }

  waitOffline(): Promise<void> {
    return unsupported('waitOffline');
  }

  setFault(): Promise<void> {
    return unsupported('setFault');
  }

  submitLog(): Promise<void> {
    return unsupported('submitLog');
  }

  async openSignedOut(page: Page): Promise<void> {
    await gotoMocked(page, '/?mockScenario=signed-out');
  }

  async signIn(page: Page, user: TestUser): Promise<void> {
    await gotoMocked(page, '/signin?mockScenario=signed-out');
    await submitSignIn(page, user.username, user.password);
    await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible();
  }

  waitUntilReady(): Promise<void> {
    return Promise.resolve();
  }
}
