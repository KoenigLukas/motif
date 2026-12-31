import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_FLOORS, MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';

// A drag needs the layout jsdom lacks: the test drives the options of the latest render; house.spec.ts drags with the mouse.
type DndOptions = Parameters<typeof import('react-aria-components').useDragAndDrop>[0];
const dnd = vi.hoisted(() => ({ options: null as unknown }));
vi.mock('react-aria-components', async (original) => {
  const actual = await original<typeof import('react-aria-components')>();
  return { ...actual, useDragAndDrop: (options: DndOptions) => actual.useDragAndDrop((dnd.options = options) as DndOptions) };
});

const { server, store } = mockServerLifecycle('floors');

const names = () => store.floors.map(({ name }) => name);

async function openDialog() {
  const user = userEvent.setup();
  renderPage('/house', { '/house': <HousePage /> });
  await user.click(await screen.findByRole('button', { name: 'Floors' }, WAIT));
  const dialog = await screen.findByRole('dialog', { name: 'Floors' }, WAIT);
  return { user, dialog };
}

const rows = (dialog: HTMLElement) =>
  within(within(dialog).getByRole('grid', { name: 'Floors' })).getAllByRole('row').map((row) => row.textContent);

describe('The floors dialog of the house', { timeout: 20_000 }, () => {
  // Verifies: FR-ROOM-011, NFR-APP-002 (the highest floor first; a new one comes on top, its name is unique)
  it('lists the highest floor first and adds one on top from the keyboard', async () => {
    const { user, dialog } = await openDialog();
    await waitFor(() => expect(rows(dialog)).toEqual(['Upstairs', 'Ground floor', 'Basement']), WAIT);
    const field = within(dialog).getByRole('textbox', { name: 'New floor' });
    await user.type(field, 'upstairs{Enter}');
    expect(await within(dialog).findByText("A floor called 'upstairs' already exists. Choose a different name.", undefined, WAIT)).toBeInTheDocument();
    await user.clear(field);
    await user.type(field, 'Roof{Enter}');
    await waitFor(() => expect(rows(dialog)[0]).toBe('Roof'), WAIT);
    expect(names().at(-1)).toBe('Roof');
    expect(field).toHaveValue('');
    expect(field).toHaveFocus();
  });

  // Verifies: FR-ROOM-011, NFR-APP-002 (the order is changed by keyboard and the button keeps the focus, also at the end)
  it('moves a floor up and down and keeps the focus on the button', async () => {
    const { user, dialog } = await openDialog();
    const up = await within(dialog).findByRole('button', { name: 'Move Basement up' }, WAIT);
    up.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(names()).toEqual(['Ground floor', 'Basement', 'Upstairs']), WAIT);
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Move Basement up' })).toHaveFocus());
    await user.keyboard('{Enter}');
    await waitFor(() => expect(names().at(-1)).toBe('Basement'), WAIT);
    const atTop = within(dialog).getByRole('button', { name: 'Move Basement up' });
    await waitFor(() => expect(atTop).toHaveFocus());
    expect(atTop).toHaveAttribute('aria-disabled', 'true');
    await user.keyboard('{Enter}');
    await user.click(within(dialog).getByRole('button', { name: 'Move Basement down' }));
    await waitFor(() => expect(names()).toEqual(['Ground floor', 'Basement', 'Upstairs']), WAIT);
  });

  // Verifies: FR-ROOM-011 (rename, and delete after a question that says the rooms stay)
  it('renames a floor and deletes one, its rooms staying without a floor', async () => {
    const { user, dialog } = await openDialog();
    await user.click(await within(dialog).findByRole('button', { name: 'Rename Basement' }, WAIT));
    const rename = await screen.findByRole('alertdialog', { name: 'Rename floor' });
    const name = within(rename).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Cellar{Enter}');
    expect(await within(dialog).findByText('Cellar', undefined, WAIT)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Delete Upstairs' }));
    const question = await screen.findByRole('alertdialog', { name: 'Delete floor Upstairs?' });
    expect(question).toHaveTextContent('Its rooms stay, without a floor.');
    await user.click(within(question).getByRole('button', { name: 'Delete floor' }));
    await waitFor(() => expect(rows(dialog)).toEqual(['Ground floor', 'Cellar']), WAIT);
    expect(store.permissions.findRoom(MOCK_IDS.studyRoom)!.floorId).toBeNull();
    await waitFor(() => expect(within(dialog).getByRole('textbox', { name: 'New floor' })).toHaveFocus());
  });

  // Verifies: FR-ROOM-011 (an order made stale by another administrator is said and read again)
  it('says that the floors were changed by someone else and shows them as they are', async () => {
    const { user, dialog } = await openDialog();
    const up = await within(dialog).findByRole('button', { name: 'Move Basement up' }, WAIT);
    server.use(http.put('*/api/v1/floors', () => {
      store.floors.push({ id: '0193a5f2-7c1e-7000-8000-000000000699', name: 'Roof' });
      return createErrorResponse('validation_failed');
    }, { once: true }));
    await user.click(up);
    expect(await within(dialog).findByText('Another administrator changed the floors. Here they are as they are now.', undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(rows(dialog)).toEqual(['Roof', 'Upstairs', 'Ground floor', 'Basement']), WAIT);
  });

  // Verifies: FR-ROOM-011 (every press counts, also while an older order is still on its way)
  it('keeps the order asked for when an older list is read meanwhile', async () => {
    const { user, dialog } = await openDialog();
    const up = await within(dialog).findByRole('button', { name: 'Move Basement up' }, WAIT);
    const sent: unknown[] = [];
    let answer = () => {};
    const held = new Promise<void>((resolve) => { answer = resolve; });
    server.use(http.put('*/api/v1/floors', async ({ request }) => {
      sent.push(((await request.clone().json()) as { floorIds: unknown }).floorIds);
      await held;
    }));
    await user.click(up);
    // A change from elsewhere makes the dialog read the floors again, still in the old order.
    store.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'floor' });
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(rows(dialog)).toEqual(['Upstairs', 'Basement', 'Ground floor']);
    await user.click(up);
    answer();
    await waitFor(() => expect(sent).toHaveLength(2), WAIT);
    await waitFor(() => expect(store.floors.map(({ name }) => name)).toEqual(['Ground floor', 'Upstairs', 'Basement']), WAIT);
    expect(rows(dialog)).toEqual(['Basement', 'Upstairs', 'Ground floor']);
  });

  // Verifies: FR-ROOM-011 (a floor dropped above or under another goes there, and back where it was sends nothing)
  it('puts a dragged floor where it is dropped', async () => {
    const { dialog } = await openDialog();
    await waitFor(() => expect(rows(dialog)).toEqual(['Upstairs', 'Ground floor', 'Basement']), WAIT);
    const { basement, ground, upstairs } = MOCK_FLOORS;
    const orders: unknown[] = [];
    server.use(http.put('*/api/v1/floors', async ({ request }) => void orders.push(((await request.clone().json()) as { floorIds: unknown }).floorIds)));
    const drop = (id: string, dropPosition: 'before' | 'after', key: string) => act(() =>
      (dnd.options as Required<Pick<DndOptions, 'onReorder'>>).onReorder({ keys: new Set([id]), target: { type: 'item', key, dropPosition } } as never));
    drop(upstairs.id, 'after', basement.id);
    await waitFor(() => expect(names()).toEqual(['Upstairs', 'Basement', 'Ground floor']), WAIT);
    expect(rows(dialog)).toEqual(['Ground floor', 'Basement', 'Upstairs']);
    drop(basement.id, 'before', ground.id);
    await waitFor(() => expect(names()).toEqual(['Upstairs', 'Ground floor', 'Basement']), WAIT);
    drop(basement.id, 'before', ground.id);
    expect(orders).toEqual([[upstairs.id, basement.id, ground.id], [upstairs.id, ground.id, basement.id]]);
  });

  // Verifies: FR-ROOM-011, NFR-APP-002 (a floor that is gone is said, and the focus stays in the dialog)
  it('keeps the focus in the dialog when the renamed floor is gone', async () => {
    const { user, dialog } = await openDialog();
    await user.click(await within(dialog).findByRole('button', { name: 'Rename Upstairs' }, WAIT));
    const rename = await screen.findByRole('alertdialog', { name: 'Rename floor' });
    store.floors = store.floors.filter(({ name }) => name !== 'Upstairs');
    await user.type(within(rename).getByRole('textbox', { name: 'Name' }), ' 2{Enter}');
    expect(await within(dialog).findByText('Another administrator changed the floors. Here they are as they are now.', undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByRole('textbox', { name: 'New floor' })).toHaveFocus(), WAIT);
  });

  // Verifies: FR-ROOM-011 (what floors are for, while there are none)
  it('explains floors while there are none', async () => {
    store.floors = [];
    const { dialog } = await openDialog();
    expect(await within(dialog).findByText('Floors stack the rooms of the house as they lie above each other.', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-011 (only administrators manage floors)
  it('shows a user no button for the floors', async () => {
    store.reset('rooms');
    renderPage('/house', { '/house': <HousePage /> });
    await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    expect(screen.queryByRole('button', { name: 'Floors' })).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-018, NFR-APP-002 (the list and the move menu go floor by floor, the highest first)
  it('groups the list and the move menu by floor', async () => {
    const user = userEvent.setup();
    store.permissions.findRoom(MOCK_IDS.livingRoom)!.floorId = MOCK_FLOORS.upstairs.id;
    renderPage('/house', { '/house': <HousePage /> });
    const list = await screen.findByRole('group', { name: 'Rooms and speakers' }, WAIT);
    await waitFor(() => expect(within(list).getAllByRole('heading').map((heading) => heading.textContent)).toEqual(['Upstairs', 'Ground floor', 'Without a floor']), WAIT);
    expect(within(within(list).getByRole('list', { name: 'Upstairs' })).getByRole('button', { name: /^Study/ })).toBeInTheDocument();
    await user.click(within(list).getByRole('button', { name: /^Patio/ }));
    await user.click(await screen.findByRole('button', { name: 'Other room: move the music' }, WAIT));
    const menu = await screen.findByRole('menu');
    const groups = within(menu).getAllByRole('group');
    expect(groups.map((group) => group.getAttribute('aria-labelledby') && document.getElementById(group.getAttribute('aria-labelledby')!)!.textContent)).toEqual(['Upstairs', 'Ground floor', 'Without a floor']);
    expect(within(groups[0]!).getByRole('menuitem', { name: 'Living room' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-018 (floors that cannot be read leave the house as without floors and say so)
  it('shows the house without floors when they cannot be read', async () => {
    server.use(http.get('*/api/v1/floors', () => createErrorResponse('internal_error')));
    renderPage('/house', { '/house': <HousePage /> });
    const list = await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    expect(within(list).getByRole('button', { name: /^Study/ })).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: /try again|retry/i }, WAIT)).toBeInTheDocument();
    expect(screen.queryByText(MOCK_FLOORS.upstairs.name)).not.toBeInTheDocument();
  });
});
