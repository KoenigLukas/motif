import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { LibrariesAdminPage } from './LibraryDialogs';

const { server, store } = mockServerLifecycle('libraries-rights');

function renderList(locale: 'en' | 'de' = 'en') {
  store.reset('libraries-rights');
  return renderPage('/admin/libraries', { '/admin/libraries': <LibrariesAdminPage /> }, { locale: locale });
}

async function list(listName = 'Libraries') {
  return screen.findByRole('list', { name: listName });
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

describe('FEAT-021.13 admin libraries: uploads, optional path, delete files', { timeout: 30_000 }, () => {

  // Verifies: FR-AUDIO-012 (optional path for a folder on the server), FR-AUDIO-003
  it('LB-6 creates a folder without a path: the hint says motif creates it and no rootPath is sent', async () => {
    const user = userEvent.setup();
    let body: Record<string, unknown> = {};
    renderList();
    await list();
    await user.click(screen.getByRole('button', { name: 'New library' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'New library' });
    expect(dialog).toHaveTextContent('Leave empty and motif creates the folder.');
    server.use(
      http.post('*/libraries', async ({ request }) => {
        body = (await request.clone().json()) as Record<string, unknown>;
      }),
    );
    await user.type(within(dialog).getByRole('textbox', { name: /^Name/ }), 'Fresh');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(body).toEqual({ name: 'Fresh', kind: 'server_folder', enabled: true });
    await rowAction(user, 'Fresh', 'Edit');
    const edit = await screen.findByRole('alertdialog', { name: 'Edit library' });
    expect(edit).toHaveTextContent('Created by motif');
    expect(edit).toHaveTextContent('Folder on the server · Uploads possible');
  });

  // Verifies: FR-AUDIO-019 (library removal part: a typed path keeps its files)
  it('LB-13 keeps the files of a typed-path library and sends no deleteFiles', async () => {
    const user = userEvent.setup();
    const seen: (string | null)[] = [];
    renderList();
    await list();
    server.use(
      http.delete('*/libraries/:libraryId', ({ request }) => {
        seen.push(new URL(request.url).searchParams.get('deleteFiles'));
      }),
    );
    await rowAction(user, 'Shared drive', 'Delete');
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete library Shared drive?' });
    expect(dialog).toHaveTextContent('The files on the server are not touched.');
    expect(within(dialog).queryByRole('checkbox')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Delete library' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(seen).toEqual([null]);
  });

  // Verifies: FR-AUDIO-019 (library removal part: a server-created library deletes its files)
  it('LB-13 asks to delete the files of a server-created library and sends deleteFiles=true', async () => {
    const user = userEvent.setup();
    const seen: (string | null)[] = [];
    renderList();
    await list();
    server.use(
      http.delete('*/libraries/:libraryId', ({ request }) => {
        seen.push(new URL(request.url).searchParams.get('deleteFiles'));
      }),
    );
    await rowAction(user, 'Uploads', 'Delete');
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete library Uploads?' });
    expect(dialog).toHaveTextContent('its files on the server will be deleted. This can\'t be undone.');
    expect(dialog).not.toHaveTextContent('are not touched');
    const confirm = within(dialog).getByRole('button', { name: 'Delete library' });
    expect(confirm).toBeDisabled();
    await user.click(within(dialog).getByRole('checkbox', { name: 'Delete the files of Uploads' }));
    expect(confirm).toBeEnabled();
    await user.click(confirm);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(seen).toEqual(['true']);
    expect(screen.queryByText('Uploads', { selector: '[data-library-id]' })).toBeNull();
  });
});
