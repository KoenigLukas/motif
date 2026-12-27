import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { LibrariesAdminPage } from './LibraryDialogs';

const { server, store, controls } = mockServerLifecycle('libraries', {
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

const live = createStreamEmitter(store);

function renderList(setup?: () => void, locale: 'en' | 'de' = 'en') {
  store.reset('libraries');
  setup?.();
  return renderPage('/admin/libraries', { '/admin/libraries': <LibrariesAdminPage /> }, { locale: locale });
}

async function list() {
  return screen.findByRole('list', { name: 'Libraries' });
}

function row(name: string): HTMLElement {
  // `hidden`: the list is aria-hidden while a dialog is open.
  return screen.getByText(name, { selector: '[data-library-id]' }).closest('li') as HTMLElement;
}

/** Chooses an item of the row's "More actions" menu (LB-5, LB-9, LB-11 to LB-13). */
async function rowAction(user: ReturnType<typeof userEvent.setup>, name: string, item: string) {
  await user.click(within(row(name)).getByRole('button', { name: `More actions for ${name}` }));
  await user.click(await screen.findByRole('menuitem', { name: item }));
}

async function openCreate(user: ReturnType<typeof userEvent.setup>) {
  await list();
  await user.click(screen.getByRole('button', { name: 'New library' }));
  return screen.findByRole('alertdialog', { name: 'New library' });
}

async function openEdit(user: ReturnType<typeof userEvent.setup>, name: string) {
  await list();
  await rowAction(user, name, 'Edit');
  return screen.findByRole('alertdialog', { name: 'Edit library' });
}

describe('C6.7 library dialogs (LB-6 to LB-13, BL-14)', { timeout: 30_000 }, () => {
  beforeEach(() => {
    // jsdom has no layout: give the virtualiser of the preview pane a viewport.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(2000);
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(400);
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(64);
  });

  describe('Create', () => {

    // Verifies: FR-AUDIO-012 (Naming), FR-APP-006 (nothing sent before the form is valid)
    it('LB-7 checks field by field, keeps the text, focuses the first field and sends nothing', async () => {
      const user = userEvent.setup();
      let sent = 0;
      server.use(
        http.post('*/libraries', () => {
          sent += 1;
          return HttpResponse.json({}, { status: 500 });
        }),
      );
      renderList();
      const dialog = await openCreate(user);
      await user.click(within(dialog).getByRole('radio', { name: 'NAS share mounted on the server' }));
      await user.type(within(dialog).getByRole('textbox', { name: /^Folder path/ }), 'srv/nas');
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      expect(within(dialog).getByText('Enter a name.')).toBeInTheDocument();
      expect(within(dialog).getByText('Enter a full path starting with /.')).toBeInTheDocument();
      expect(within(dialog).getByText('Enter the mount source.')).toBeInTheDocument();
      expect(within(dialog).getByRole('textbox', { name: /^Name/ })).toHaveFocus();
      expect(within(dialog).getByRole('textbox', { name: /^Folder path/ })).toHaveValue('srv/nas');
      expect(sent).toBe(0);
    });

    // Verifies: DR-AUDIO-002 (no credentials), NFR-APP-001
    it('LB-7 refuses a path or mount source that carries a password, without repeating it', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openCreate(user);
      await user.type(within(dialog).getByRole('textbox', { name: /^Name/ }), 'Share');
      await user.click(within(dialog).getByRole('radio', { name: 'NAS share mounted on the server' }));
      await user.type(within(dialog).getByRole('textbox', { name: /^Folder path/ }), '/srv/share');
      await user.type(
        within(dialog).getByRole('textbox', { name: /^Expected mount source/ }),
        'me:hunter2@nas.local:/music',
      );
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      expect(
        within(dialog).getByText("Don't enter a password here. Mount the share on the server first."),
      ).toBeInTheDocument();
      expect(dialog).not.toHaveTextContent('hunter2@');
    });

    // Verifies: FR-AUDIO-012 (Naming: trimmed, case-insensitive)
    it('E2 compares the trimmed name with the loaded list before sending', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openCreate(user);
      await user.type(within(dialog).getByRole('textbox', { name: /^Name/ }), ' music ');
      await user.type(within(dialog).getByRole('textbox', { name: /^Folder path/ }), '/srv/other');
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      expect(
        within(dialog).getByText("A library called 'music' already exists. Choose a different name."),
      ).toBeInTheDocument();
    });

    // Verifies: DR-AUDIO-002 (no credentials), NFR-APP-001 (the alert counts the problems)
    it('E1 counts several server field errors and maps credentials_not_allowed and required', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openCreate(user);
      await user.type(within(dialog).getByRole('textbox', { name: /^Name/ }), 'Songs');
      await user.click(within(dialog).getByRole('radio', { name: 'NAS share mounted on the server' }));
      await user.type(within(dialog).getByRole('textbox', { name: /^Folder path/ }), '/srv/songs');
      await user.type(within(dialog).getByRole('textbox', { name: /^Expected mount source/ }), 'nas:/songs');
      store.setFault('/libraries', {
        kind: 'error',
        code: 'validation_failed',
        details: {
          fields: [
            { field: '/rootPath', problem: 'credentials_not_allowed' },
            { field: '/expectedMountSource', problem: 'required' },
          ],
        },
        once: true,
      });
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      expect(await within(dialog).findByText('2 problems need attention.')).toBeInTheDocument();
      expect(
        within(dialog).getByText("Don't enter a password here. Mount the share on the server first."),
      ).toBeInTheDocument();
      expect(within(dialog).getByText('Enter the mount source.')).toBeInTheDocument();
    });

    // Verifies: NFR-APP-001 (an unknown problem gets no guessed field text)
    it('E1 says only that fields need attention for a problem it has no text for', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openCreate(user);
      await user.type(within(dialog).getByRole('textbox', { name: /^Name/ }), 'Songs');
      await user.type(within(dialog).getByRole('textbox', { name: /^Folder path/ }), '/srv/songs');
      store.setFault('/libraries', {
        kind: 'error',
        code: 'validation_failed',
        details: { fields: [{ field: '/rootPath', problem: 'something_new' }] },
        once: true,
      });
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      expect(await within(dialog).findByText('Some fields need attention.')).toBeInTheDocument();
      expect(within(dialog).queryByText(/can't read this folder/)).toBeNull();
    });
  });

  describe('Edit', () => {

    // Verifies: DR-AUDIO-002 (Name-only change keeps identity, publication), FR-APP-006
    it('LB-9 renames with only the changed field, shows the returned row and toasts', async () => {
      const user = userEvent.setup();
      let body: unknown;
      renderList();
      const dialog = await openEdit(user, 'Music');
      server.use(
        http.patch('*/libraries/:libraryId', async ({ request }) => {
          body = await request.json();
          return HttpResponse.json({
            id: LIBRARY_IDS.musicLibrary,
            name: 'Songs',
            kind: 'server_folder',
            rootPath: '/srv/music',
            expectedMountSource: null,
            enabled: true,
            published: true,
            availability: 'available',
            availabilityCheckedAt: null,
          });
        }),
      );
      const name = within(dialog).getByRole('textbox', { name: /^Name/ });
      await user.clear(name);
      await user.type(name, 'Songs');
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      expect(body).toEqual({ name: 'Songs' });
      expect(row('Songs')).toHaveTextContent('/srv/music');
      expect(row('Songs')).not.toHaveTextContent('Unpublished');
      expect(await screen.findByText('Library renamed to Songs.')).toBeInTheDocument();
    });

    // Verifies: DR-AUDIO-002, FR-AUDIO-012 (D-269)
    it('LB-9 gives a library a symbol and takes it away again', async () => {
      const user = userEvent.setup();
      renderList();
      const drawn = () => row('Music').querySelector('[data-symbol]')?.getAttribute('data-symbol');
      const save = async (symbol: string) => {
        const dialog = await openEdit(user, 'Music');
        await user.click(within(dialog).getByRole(symbol === 'No symbol' ? 'button' : 'radio', { name: symbol }));
        await user.click(within(dialog).getByRole('button', { name: 'Save' }));
        await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      };
      await save('Coffee');
      await waitFor(() => expect(drawn()).toBe('coffee'));
      await save('No symbol');
      await waitFor(() => expect(drawn()).toBeUndefined());
    });

    // Verifies: FR-AUDIO-012 (Active queue prevents redirection)
    it('E5 says library_in_use only after the refusal of a path change, and a rename is allowed', async () => {
      const user = userEvent.setup();
      renderList(() => controls.setLibraryInUse(LIBRARY_IDS.musicLibrary, true));
      const dialog = await openEdit(user, 'Music');
      expect(dialog).not.toHaveTextContent('is used by playback');
      const path = within(dialog).getByRole('textbox', { name: /^Folder path/ });
      await user.clear(path);
      await user.type(path, '/srv/elsewhere');
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      expect(await within(dialog).findByText(/Music is used by playback, so it can't be changed/)).toBeInTheDocument();
      expect(within(dialog).getByRole('link', { name: 'Open playback' })).toBeInTheDocument();
      expect(row('Music')).toHaveTextContent('/srv/music');
      await user.clear(path);
      await user.type(path, '/srv/music');
      const name = within(dialog).getByRole('textbox', { name: /^Name/ });
      await user.clear(name);
      await user.type(name, 'Songs');
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      expect(row('Songs')).toBeInTheDocument();
    });

    // Verifies: FR-AUDIO-012 (Naming on edit)
    it('E2 refuses another library name before sending, but not the library own name', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openEdit(user, 'Music');
      const name = within(dialog).getByRole('textbox', { name: /^Name/ });
      await user.clear(name);
      await user.type(name, 'podcasts');
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      expect(
        within(dialog).getByText("A library called 'podcasts' already exists. Choose a different name."),
      ).toBeInTheDocument();
      await user.clear(name);
      await user.type(name, 'MUSIC');
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      expect(within(dialog).queryByText(/already exists/)).toBeNull();
    });

    // Verifies: FR-APP-002 (E11: changed under the dialog), FR-AUDIO-012
    it('E11 keeps the typed values and shows the new server values as text', async () => {
      const user = userEvent.setup();
      renderList();
      const dialog = await openEdit(user, 'Music');
      const name = within(dialog).getByRole('textbox', { name: /^Name/ });
      await user.clear(name);
      await user.type(name, 'Typed');
      await live.whenOpen();
      server.use(
        http.get('*/libraries', () =>
          HttpResponse.json({
            items: [
              {
                id: LIBRARY_IDS.musicLibrary,
                name: 'Music',
                kind: 'server_folder',
                rootPath: '/srv/music-old',
                expectedMountSource: null,
                enabled: true,
                published: true,
                availability: 'available',
                availabilityCheckedAt: null,
              },
            ],
          }),
        ),
      );
      live.changed('library');
      expect(await within(dialog).findByText(/This library changed/, {}, { timeout: 3000 })).toBeInTheDocument();
      expect(dialog).toHaveTextContent('/srv/music-old');
      expect(name).toHaveValue('Typed');
    });
  });
});
