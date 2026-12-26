import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import type { MockScenarioName } from '../../mock/scenarios';
import { dropOrder, groupRange, moveEntry, sameGroup, stepEntry } from './reorder';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { LibraryFilesPage } from './LibraryFilesPage';
import type { LibraryEntry } from '../../api';

// A pointer or keyboard drag needs layout jsdom lacks: the tests drive the options of the list's
// useDragAndDrop (the latest render's), the way the queue tests do.
type DndOptions = Parameters<typeof import('react-aria-components').useDragAndDrop>[0];
const dnd = vi.hoisted(() => ({ options: null as unknown }));
vi.mock('react-aria-components', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-aria-components')>();
  return {
    ...actual,
    useDragAndDrop: (options: DndOptions) => {
      dnd.options = options;
      return actual.useDragAndDrop(options);
    },
  };
});
const options = () => dnd.options as Required<Pick<DndOptions, 'onReorder' | 'onDragStart' | 'onDragEnd' | 'getDropOperation'>>;

const { server, store, controls } = mockServerLifecycle('libraries-rights', {
  beforeAll: () => {
    server.events.on('request:start', ({ request }) => {
      const url = new URL(request.url);
      if (!url.pathname.includes('/libraries/')) {
        return;
      }
      void request
        .clone()
        .text()
        .then((text) => {
          sent.push({ method: request.method, url, body: text ? (JSON.parse(text) as Sent['body']) : null });
        });
    });
  },
  afterEach: () => {
    controls.setDelayMs(0);
  },
  afterAll: () => {
    server.events.removeAllListeners();
  },
});

const UPLOADS = `/libraries/${LIBRARY_IDS.uploadsLibrary}`;

interface Sent {
  readonly method: string;
  readonly url: URL;
  readonly body: { folderId: string | null; itemIds: string[] } | null;
}

let sent: Sent[] = [];

function renderAt(path: string, scenario: MockScenarioName = 'libraries-rights') {
  store.reset(scenario);
  sent = [];
  return renderPage(path, { '/libraries/:libraryId': <LibraryFilesPage /> }, { locale: 'en' });
}

/** Opens the menu of the folder's tools and presses one. */
async function pressTool(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole('button', { name: 'Manage this folder' }, WAIT));
  await user.click(await screen.findByRole('menuitem', { name }));
}

/** The list of "Arrange", which holds the handles; it is opened once the folder is there. */
async function entryList(name = 'Uploads') {
  await pressTool(userEvent.setup(), 'Arrange');
  return screen.findByRole('grid', { name: `Files in ${name}` });
}

const rowsOf = (list: HTMLElement) => within(list).getAllByRole('row');

/** The names of the rows, top to bottom, read from the "Actions for" button of each. */
function names(list: HTMLElement): string[] {
  return rowsOf(list).map((li) => li.querySelector('[data-entry-actions]')?.getAttribute('aria-label')?.replace(/^Actions for /, '') ?? '');
}

const idsOf = (list: HTMLElement) => rowsOf(list).map((li) => li.getAttribute('data-entry-id') ?? '');


/** The page's live regions (the status line and the toast region), as one text. */
const statusText = () =>
  screen
    .getAllByRole('status')
    .map((region) => region.textContent ?? '')
    .join(' ');

const lastOrder = () => [...sent].reverse().find((request) => request.method === 'PUT');
const itemReads = () => sent.filter((request) => request.method === 'GET' && request.url.pathname.endsWith('/items')).length;
const puts = () => sent.filter((request) => request.method === 'PUT');

const dragEvent = (key: string) => ({ type: 'dragstart', keys: new Set([key]), x: 0, y: 0 });

describe('FEAT-021.15a reorder, Reset order and sort on the file page (LF-12 to LF-14, LF-5a)', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-020
  it('reorder helpers resolve a drop by ID and keep a move inside its own group', () => {
    const entry = (type: 'file' | 'folder', itemId: string) => ({ type, itemId, name: itemId }) as LibraryEntry;
    const list = [entry('folder', 'a'), entry('folder', 'b'), entry('file', 'c'), entry('file', 'd'), entry('file', 'e')];
    expect(groupRange(list, 1)).toEqual({ start: 0, end: 2 });
    expect(groupRange(list, 3)).toEqual({ start: 2, end: 5 });
    expect(moveEntry(['a', 'b', 'c'], 0, 2)).toEqual(['b', 'c', 'a']);
    expect(sameGroup(list, 'a', 'b')).toBe(true);
    expect(sameGroup(list, 'a', 'c')).toBe(false);
    expect(sameGroup(list, 'a', 'gone')).toBe(false);
    expect(dropOrder(list, 'c', 'e', 'after')?.map((e) => e.itemId)).toEqual(['a', 'b', 'd', 'e', 'c']);
    expect(dropOrder(list, 'e', 'c', 'before')?.map((e) => e.itemId)).toEqual(['a', 'b', 'e', 'c', 'd']);
    // The group boundary, a drop in place and a vanished entry give no order.
    expect(dropOrder(list, 'c', 'b', 'after')).toBeNull();
    expect(dropOrder(list, 'c', 'd', 'before')).toBeNull();
    expect(dropOrder(list, 'c', 'gone', 'before')).toBeNull();
    expect(stepEntry(list, 'd', 'up')?.map((e) => e.itemId)).toEqual(['a', 'b', 'd', 'c', 'e']);
    expect(stepEntry(list, 'c', 'up')).toBeNull();
    expect(stepEntry(list, 'e', 'down')).toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-PERM-002, FR-APP-006
  it('LF-12 a move shows at once, is said with the answer, and shows the returned order', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    const first = before[0] ?? '';
    // The save is held until the test lets it go, so the in-flight steps never race a timer (a
    // fixed delay failed when the machine was busy: the answer came before the second menu closed).
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.put(
        '*/libraries/*/order',
        async () => {
          await held;
        },
        { once: true },
      ),
    );
    await user.click(within(list).getByRole('button', { name: `Actions for ${first}` }));
    // The reason is part of the name (WCAG 2.5.3).
    expect(await screen.findByRole('menuitem', { name: 'Move up Already first.' })).toHaveAttribute('aria-disabled', 'true');
    await user.click(await screen.findByRole('menuitem', { name: 'Move down' }));
    // In flight: the new order, further moves possible, no status yet.
    const expected = [before[1], before[0], ...before.slice(2)];
    expect(names(list)).toEqual(expected);
    expect(statusText()).not.toContain('Moved');
    const readsBefore = itemReads();
    await user.click(within(list).getByRole('button', { name: `Actions for ${first}` }));
    expect(await screen.findByRole('menuitem', { name: 'Move up' })).not.toHaveAttribute('aria-disabled');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('menuitem', { name: 'Move up' })).toBeNull());
    release();
    await waitFor(() => expect(statusText()).toContain(`Moved ${first} down. Now 2 of ${before.length}.`));
    expect(names(list)).toEqual(expected);
    // The answer is shown as it is: no extra read of the folder.
    expect(itemReads()).toBe(readsBefore);
    const order = lastOrder();
    expect(order?.body?.folderId).toBeNull();
    expect(order?.body?.itemIds).toEqual(idsOf(list));
    expect(order?.body?.itemIds).toHaveLength(before.length);
    await waitFor(() => expect(within(list).getByRole('button', { name: `Actions for ${first}` })).toHaveFocus());
    // A saved order exists now: Reset order appears.
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await user.click(await screen.findByRole('button', { name: 'Manage this folder' }));
    expect(await screen.findByRole('menuitem', { name: 'Reset order' })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-020, NFR-APP-002 (BUG-032: the answer does not pull focus out of another row's open menu)
  it('LF-13 an answer that comes while another row menu is open leaves focus in that menu', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    const [first = '', , third = ''] = before;
    const ids = idsOf(list);
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.put(
        '*/libraries/*/order',
        async () => {
          await held;
        },
        { once: true },
      ),
    );
    await user.click(within(list).getByRole('button', { name: `Actions for ${first}` }));
    await user.click(await screen.findByRole('menuitem', { name: 'Move down' }));
    await user.click(within(list).getByRole('button', { name: `Actions for ${third}` }));
    const menu = await screen.findByRole('menu');
    release();
    // The open menu hides the rows from the accessibility tree: wait on the DOM.
    await waitFor(() => expect([...list.querySelectorAll('[data-entry-id]')].map((li) => li.getAttribute('data-entry-id'))).toEqual([ids[1], ids[0], ...ids.slice(2)]));
    // Give a late focus move its chance: it must not take focus out of the open menu.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(menu).toBeInTheDocument();
    expect(menu.contains(document.activeElement)).toBe(true);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(within(list).getByRole('button', { name: `Actions for ${third}` })).toHaveFocus());
  });

  // Verifies: FR-AUDIO-020, NFR-APP-002
  it('LF-13 moves a cover from its own menu, says where it is now and keeps the focus on the menu', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const grid = await screen.findByRole('grid', { name: 'Folders in Uploads' }, WAIT);
    const folders = () => within(grid).getAllByRole('row').map((cell) => cell.querySelector('[data-entry-actions]')?.getAttribute('data-entry-actions'));
    const before = folders();
    const menu = () => grid.querySelector<HTMLElement>(`[data-entry-actions="${before[0]}"]`)!;
    await user.click(menu());
    expect(await screen.findByRole('menuitem', { name: 'Move up Already first.' })).toHaveAttribute('aria-disabled', 'true');
    await user.click(screen.getByRole('menuitem', { name: 'Move down' }));
    await waitFor(() => expect(folders()).toEqual([before[1], before[0], ...before.slice(2)]));
    await waitFor(() => expect(statusText()).toMatch(/Moved .+ down\. Now 2 of \d+\./));
    await waitFor(() => expect(menu()).toHaveFocus());
  });

  // Verifies: FR-AUDIO-020
  it('LF-14 asks before it resets the order, then the folder is back in the order of names', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    await user.click(within(list).getByRole('button', { name: `Actions for ${before[0]}` }));
    await user.click(await screen.findByRole('menuitem', { name: 'Move down' }));
    await waitFor(() => expect(names(list)).not.toEqual(before), WAIT);
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await pressTool(user, 'Reset order');
    const question = await screen.findByRole('alertdialog', { name: 'Reset the order of Uploads?' });
    await user.click(within(question).getByRole('button', { name: 'Reset order' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(lastOrder()?.body?.itemIds).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Manage this folder' }));
    expect(screen.queryByRole('menuitem', { name: 'Reset order' })).toBeNull();
    await user.click(await screen.findByRole('menuitem', { name: 'Arrange' }));
    expect(names(await screen.findByRole('grid', { name: 'Files in Uploads' }))).toEqual(before);
  });

  // Verifies: FR-AUDIO-020
  it('LF-5a leaves the sort of this reader before it arranges, and ends with Done', async () => {
    const user = userEvent.setup();
    renderAt(`${UPLOADS}?sort=name`);
    await pressTool(user, 'Arrange');
    expect(await screen.findByRole('grid', { name: 'Files in Uploads' })).toBeInTheDocument();
    expect(sent[sent.length - 1]?.url.searchParams.get('sort') ?? 'default').toBe('default');
    const done = screen.getByRole('button', { name: 'Done' });
    await waitFor(() => expect(done).toHaveFocus());
    // It stands in place of the menu.
    expect(screen.queryByRole('button', { name: 'Manage this folder' })).toBeNull();
    await user.click(done);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Manage this folder' })).toHaveFocus());
    expect(await screen.findByRole('grid', { name: 'Folders in Uploads' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'My order' })).toBeChecked();
  });

  // Verifies: FR-AUDIO-020
  it('LF-12 a drop sends the whole folder by ID, shows it at once and announces it with the answer', async () => {
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    const ids = idsOf(list);
    controls.setDelayMs(300);
    act(() => options().onDragStart(dragEvent(ids[0] ?? '') as never));
    act(() => options().onReorder({ keys: new Set([ids[0]]), target: { type: 'item', key: ids[1], dropPosition: 'after' }, isInternal: true, dropOperation: 'move' } as never));
    expect(names(list)).toEqual([before[1], before[0], ...before.slice(2)]);
    expect(statusText()).not.toContain('Moved');
    await waitFor(() => expect(statusText()).toContain(`Moved ${before[0]} to position 2 of ${before.length}.`));
    expect(lastOrder()?.body?.itemIds).toEqual([ids[1], ids[0], ...ids.slice(2)]);
    act(() => options().onDragEnd({ type: 'dragend', keys: new Set([ids[0]]), x: 0, y: 0, dropOperation: 'move', isInternal: true } as never));
  });

  // Verifies: FR-AUDIO-020, FR-APP-017
  it('LF-12 an entry is dropped only inside its own group, decided by ID', async () => {
    renderAt(UPLOADS);
    const list = await entryList();
    const ids = idsOf(list);
    const folderId = ids[0] ?? '';
    const fileId = ids[ids.length - 1] ?? '';
    act(() => options().onDragStart(dragEvent(folderId) as never));
    const target = (key: string, dropPosition: 'before' | 'after' | 'on') => ({ type: 'item', key, dropPosition }) as never;
    expect(options().getDropOperation(target(ids[1] ?? '', 'after'), {} as never, ['move'])).toBe('move');
    expect(options().getDropOperation(target(fileId, 'before'), {} as never, ['move'])).toBe('cancel');
    expect(options().getDropOperation(target(ids[1] ?? '', 'on'), {} as never, ['move'])).toBe('cancel');
    expect(options().getDropOperation({ type: 'root' } as never, {} as never, ['move'])).toBe('cancel');
    // A drop that gets through anyway sends nothing.
    act(() => options().onReorder({ keys: new Set([folderId]), target: target(fileId, 'before'), isInternal: true, dropOperation: 'move' } as never));
    expect(puts()).toHaveLength(0);
    act(() => options().onDragEnd({ type: 'dragend', keys: new Set([folderId]), x: 0, y: 0, dropOperation: 'cancel', isInternal: true } as never));
  });

  // Verifies: FR-AUDIO-020
  it('LF-12 a refused save brings the old order back and says so', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    server.use(
      http.put('*/libraries/*/order', () =>
        HttpResponse.json({ error: { code: 'internal_error', message: 'Something broke.' } }, { status: 500 }),
      ),
    );
    await user.click(within(list).getByRole('button', { name: `Actions for ${before[0]}` }));
    await user.click(await screen.findByRole('menuitem', { name: 'Move down' }));
    expect((await screen.findAllByRole('alert')).length).toBeGreaterThan(0);
    expect(names(list)).toEqual(before);
    expect(statusText()).not.toContain('Moved');
    await waitFor(() => expect(within(list).getByRole('button', { name: `Actions for ${before[0]}` })).toHaveFocus());
  });

  // Verifies: FR-AUDIO-020
  it('E13 an entry that is no longer in the folder shows the changed-folder text and re-reads', async () => {
    const user = userEvent.setup();
    renderAt(UPLOADS);
    const list = await entryList();
    const before = names(list);
    server.use(
      http.put('*/libraries/*/order', () =>
        HttpResponse.json(
          { error: { code: 'validation_failed', message: 'Validation failed.', details: { fields: [{ field: '/itemIds', problem: 'not_in_folder' }] } } },
          { status: 400 },
        ),
      ),
    );
    await user.click(within(list).getByRole('button', { name: `Actions for ${before[0]}` }));
    await user.click(await screen.findByRole('menuitem', { name: 'Move down' }));
    expect(await screen.findByText('The folder changed while you were reordering. The list was updated.')).toBeInTheDocument();
    await waitFor(() => expect(names(list)).toEqual(before));
    expect(sent.filter((request) => request.method === 'GET' && request.url.pathname.endsWith('/items')).length).toBeGreaterThan(1);
  });
});
