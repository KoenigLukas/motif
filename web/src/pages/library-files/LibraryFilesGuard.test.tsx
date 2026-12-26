import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { audioFixtures } from '../../../e2e/audioFixtures';
import { ELSEWHERE_TEST_ID, latestLocation, mockServerLifecycle, renderMotifApp, renderPage, testRouter, WAIT } from '../../test/mockApp';
import { LibraryFilesPage } from './LibraryFilesPage';

const { server, store, controls } = mockServerLifecycle('libraries-rights', {
  afterEach: () => {
    controls.setLibraryUploadBehavior({ delayMs: 0 });
  },
});

const UPLOADS = `/libraries/${LIBRARY_IDS.uploadsLibrary}`;

const FILES_ROUTE = { '/libraries/:libraryId': <LibraryFilesPage /> };

function renderAt(path: string) {
  store.reset('libraries-rights');
  return renderPage(path, FILES_ROUTE, { locale: 'en' });
}

/** The whole app, for the tests whose subject is the shell's navigation link or its Sign out. */
function renderAppAt(path: string) {
  store.reset('libraries-rights');
  return renderMotifApp(path, { locale: 'en' });
}

const entryList = () => screen.findByRole('grid', { name: 'Folders in Uploads' });
const wav = () => new File([new Uint8Array(audioFixtures.wav().buffer)], 'Chime.wav', { type: 'audio/wav' });

/** Starts an upload that stays running (the mock holds it for a minute). */
async function startRunningUpload(user: ReturnType<typeof userEvent.setup>) {
  controls.setLibraryUploadBehavior({ delayMs: 60_000 });
  await user.upload(screen.getByTestId('upload-file-input'), wav());
  const uploads = await screen.findByRole('list', { name: 'Uploads' });
  await within(uploads).findByRole('button', { name: 'Cancel upload of Chime.wav' });
  return uploads;
}

describe('FEAT-021.14a file page review fixes', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-018
  it('LF-7 asks before the navigation link leaves; Stay keeps the upload, Leave cancels it and goes', async () => {
    const user = userEvent.setup();
    renderAppAt(UPLOADS);
    await entryList();
    const uploads = await startRunningUpload(user);
    await user.click(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Home' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Uploads are still running.' });
    await user.click(within(dialog).getByRole('button', { name: 'Stay' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(within(uploads).queryByText('Cancelled.')).toBeNull();
    await user.click(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Home' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Leave and cancel' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-018
  it('LF-7 asks on browser Back while an upload runs; Stay keeps it, Leave cancels it and goes back', async () => {
    const user = userEvent.setup();
    store.reset('libraries-rights');
    renderPage('/libraries', FILES_ROUTE, { locale: 'en', track: true });
    await screen.findByTestId(ELSEWHERE_TEST_ID);
    act(() => {
      void testRouter().navigate(UPLOADS);
    });
    await entryList();
    const uploads = await startRunningUpload(user);
    const goBack = () =>
      act(() => {
        void testRouter().navigate(-1);
      });
    goBack();
    const dialog = await screen.findByRole('alertdialog', { name: 'Uploads are still running.' });
    await user.click(within(dialog).getByRole('button', { name: 'Stay' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(latestLocation().pathname).toBe(UPLOADS);
    expect(within(uploads).queryByText('Cancelled.')).toBeNull();
    goBack();
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Leave and cancel' }));
    await waitFor(() => expect(latestLocation().pathname).toBe('/libraries'));
    // Back went back: the files page is the entry ahead, not a new one behind.
    expect(latestLocation()).toMatchObject({ pathname: '/libraries', navigationType: 'POP' });
    expect(testRouter().state.historyAction).toBe('POP');
  });

  // Verifies: FR-AUDIO-018
  it('LF-7 lets the sign-out through while an upload runs, without asking', async () => {
    const user = userEvent.setup();
    renderAppAt(UPLOADS);
    await entryList();
    await startRunningUpload(user);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  // Verifies: FR-AUDIO-019
  it('LF-10 counts the folder path in the 192 bytes, and explains a name the server refuses', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    await user.click(within(list).getByRole('button', { name: 'Open Inbox' }));
    await screen.findByRole('heading', { level: 1, name: 'Inbox' });
    await user.click(screen.getByRole('button', { name: 'Manage this folder' }));
    await user.click(await screen.findByRole('menuitem', { name: 'New folder' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'New folder' });
    // "Inbox/" is 6 bytes: 188 characters pass on their own, but not inside Inbox.
    await user.type(within(dialog).getByLabelText(/Name/), 'a'.repeat(188));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByText('This name is too long. Use a shorter name.')).toBeInTheDocument();
    await user.clear(within(dialog).getByLabelText(/Name/));
    store.setFault(`/libraries/${LIBRARY_IDS.uploadsLibrary}/folders`, {
      kind: 'error',
      code: 'validation_failed',
      details: { fields: [{ field: '/name', problem: 'invalid_format' }] },
      once: true,
    });
    await user.type(within(dialog).getByLabelText(/Name/), 'Live');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByText(/The server doesn't accept this name/)).toBeInTheDocument();
  });

  // Verifies: FR-PERM-006, FR-AUDIO-018
  it('LF-16 says nothing about lost rights, and keeps no upload rows, when another library is opened', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    await entryList();
    await user.upload(screen.getByTestId('upload-file-input'), wav());
    const uploads = await screen.findByRole('list', { name: 'Uploads' });
    await within(uploads).findByText(/^Uploaded/);
    server.use(
      http.get('*/libraries', () =>
        HttpResponse.json({
          items: [
            { id: LIBRARY_IDS.uploadsLibrary, name: 'Uploads', published: true, availability: 'available', canUpload: true, rights: { use: true, manage: true } },
            { id: LIBRARY_IDS.podcastsLibrary, name: 'Podcasts', published: true, availability: 'available', canUpload: false, rights: { use: true, manage: false } },
          ],
        }),
      ),
    );
    controls.setLibraryPublishedExternally(LIBRARY_IDS.uploadsLibrary, true);
    const libraries = await screen.findByRole('navigation', { name: 'Libraries' });
    await waitFor(() => expect(within(libraries).getAllByRole('link')).toHaveLength(2));
    await user.click(within(libraries).getByRole('link', { name: 'Podcasts' }));
    await screen.findByRole('grid', { name: 'Folders in Podcasts' });
    expect(screen.queryByRole('list', { name: 'Uploads' })).toBeNull();
    expect(screen.queryByText('You can no longer change this library.')).toBeNull();
  });

  // Verifies: FR-PERM-006
  it('LF-16 stops the running uploads and removes the controls when Manage is lost while the page is open', async () => {
    const user = userEvent.setup();
    type ListBody = { items: { rights: { manage: boolean }; canUpload: boolean }[] };
    let real: ListBody | null = null;
    server.events.on('response:mocked', ({ request, response }) => {
      if (request.method === 'GET' && new URL(request.url).pathname.endsWith('/libraries')) {
        void response.clone().json().then((body: ListBody) => {
          real = body;
        });
      }
    });
    renderAt(UPLOADS);
    await entryList();
    const uploads = await startRunningUpload(user);
    await waitFor(() => expect(real).not.toBeNull());
    server.use(
      http.get('*/libraries', () => {
        const body = real as unknown as ListBody;
        return HttpResponse.json({
          ...body,
          items: body.items.map((item) => ({ ...item, rights: { ...item.rights, manage: false }, canUpload: false })),
        });
      }),
    );
    controls.setLibraryPublishedExternally(LIBRARY_IDS.uploadsLibrary, true);
    await waitFor(() => expect(screen.queryByTestId('upload-drop-zone')).toBeNull());
    expect(screen.queryByRole('button', { name: 'Manage this folder' })).toBeNull();
    expect(await within(uploads).findByText("You can't change this library. Ask an administrator for access.")).toBeInTheDocument();
    expect(screen.getByText('You can no longer change this library.')).toBeInTheDocument();
    // It says nothing about the next library.
    await user.click(within(screen.getByRole('navigation', { name: 'Libraries' })).getByRole('link', { name: 'Podcasts' }));
    await screen.findByRole('grid', { name: 'Folders in Podcasts' }, WAIT);
    expect(screen.queryByText('You can no longer change this library.')).toBeNull();
  });

  // Verifies: FR-PERM-006, FR-AUDIO-020
  it('LF-16 does not go on arranging when Manage comes back after it was lost', async () => {
    const user = userEvent.setup();
    let canManage = true;
    server.use(
      http.get('*/libraries', () =>
        HttpResponse.json({
          items: [{ id: LIBRARY_IDS.uploadsLibrary, name: 'Uploads', published: true, availability: 'available', canUpload: canManage, rights: { use: true, manage: canManage } }],
        }),
      ),
    );
    renderAt(UPLOADS);
    await user.click(await screen.findByRole('button', { name: 'Manage this folder' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Arrange' }));
    await screen.findByRole('grid', { name: 'Files in Uploads' }, WAIT);
    canManage = false;
    controls.setLibraryPublishedExternally(LIBRARY_IDS.uploadsLibrary, true);
    await screen.findByRole('grid', { name: 'Folders in Uploads' }, WAIT);
    canManage = true;
    controls.setLibraryPublishedExternally(LIBRARY_IDS.uploadsLibrary, false);
    expect(await screen.findByRole('button', { name: 'Manage this folder' }, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('grid', { name: 'Files in Uploads' })).toBeNull();
  });
});
