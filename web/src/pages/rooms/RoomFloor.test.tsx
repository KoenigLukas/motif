import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_FLOORS, MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { RoomCreateDialog } from './RoomCreateDialog';
import { RoomDetailPage } from './RoomDetailPage';

const { server, store } = mockServerLifecycle('floors');

const { ground, upstairs } = MOCK_FLOORS;

/** The body of each PATCH or POST of a room; the request goes on to the mock. */
function bodies(): unknown[] {
  const sent: unknown[] = [];
  const note = async ({ request }: { request: Request }) => {
    sent.push(await request.clone().json());
  };
  server.use(http.patch('*/api/v1/rooms/:roomId', note), http.post('*/api/v1/rooms', note));
  return sent;
}

async function openEdit() {
  const user = userEvent.setup();
  renderPage(`/rooms/${MOCK_IDS.kitchenRoom}`, { '/rooms/:roomId/play?': <RoomDetailPage /> });
  await user.click(await screen.findByRole('button', { name: 'Edit details' }, WAIT));
  return { user, dialog: await screen.findByRole('alertdialog') };
}

describe('The floor of a room in its dialogs', { timeout: 20_000 }, () => {
  // Verifies: FR-ROOM-002, FR-ROOM-011 (the floors from the highest to the lowest; sent only when changed)
  it('offers the floors in Edit details and sends the floor only when it changed', async () => {
    const sent = bodies();
    const { user, dialog } = await openEdit();
    const select = await within(dialog).findByRole('button', { name: /Floor/ }, WAIT);
    expect(select).toHaveTextContent(ground.name);
    await user.click(select);
    expect((await screen.findAllByRole('option')).map((option) => option.textContent)).toEqual(['Upstairs', 'Ground floor', 'Basement', 'No floor']);
    await user.click(screen.getByRole('option', { name: 'Upstairs' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent).toEqual([{ floorId: upstairs.id }]), WAIT);
  });

  // Verifies: FR-ROOM-002 (an untouched floor is not part of a change)
  it('leaves the floor out when only the name changed', async () => {
    const sent = bodies();
    const { user, dialog } = await openEdit();
    await within(dialog).findByRole('button', { name: /Floor/ }, WAIT);
    const name = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Cookery{Enter}');
    await waitFor(() => expect(sent).toEqual([{ name: 'Cookery' }]), WAIT);
  });

  // Verifies: FR-ROOM-002, FR-ROOM-011 (a new room takes its floor with it)
  it('creates a room on the chosen floor', async () => {
    const user = userEvent.setup();
    const sent = bodies();
    renderPage('/rooms', { '/rooms': <RoomCreateDialog isOpen onClose={() => undefined} onCreated={() => undefined} /> });
    const dialog = await screen.findByRole('alertdialog', undefined, WAIT);
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Hall');
    const select = await within(dialog).findByRole('button', { name: /Floor/ }, WAIT);
    expect(select).toHaveTextContent('No floor');
    await user.click(select);
    await user.click(await screen.findByRole('option', { name: 'Ground floor' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(sent).toEqual([{ name: 'Hall', floorId: ground.id }]), WAIT);
  });

  // Verifies: FR-ROOM-002, FR-ROOM-011 (a floor deleted while the dialog is open is said there)
  it('says that the chosen floor is gone and keeps the dialog', async () => {
    const { user, dialog } = await openEdit();
    await user.click(await within(dialog).findByRole('button', { name: /Floor/ }, WAIT));
    await user.click(await screen.findByRole('option', { name: 'Upstairs' }));
    store.floors = store.floors.filter(({ id }) => id !== upstairs.id);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('That floor no longer exists. Choose another one.', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-002 (a floor that is not saved yet is not lost by asking to delete the room)
  it('asks about an unsaved floor before the room is deleted', async () => {
    const { user, dialog } = await openEdit();
    await user.click(await within(dialog).findByRole('button', { name: /Floor/ }, WAIT));
    await user.click(await screen.findByRole('option', { name: 'Upstairs' }));
    await user.click(within(dialog).getByRole('button', { name: 'Delete room' }));
    expect(await screen.findByText(/^Your changes to Kitchen are not saved/, undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-011 (without floors the dialog is as before)
  it('shows no floor to choose while there are none', async () => {
    store.floors = [];
    let reads = 0;
    server.use(http.get('*/api/v1/floors', () => void reads++));
    const { dialog } = await openEdit();
    await waitFor(() => expect(reads).toBeGreaterThan(0), WAIT);
    expect(within(dialog).queryByRole('button', { name: /Floor/ })).not.toBeInTheDocument();
  });
});
