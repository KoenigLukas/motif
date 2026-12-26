import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { createAppIntl } from '../../i18n';
import { formatMetres, parseSizeMetres, positionShort, positionText, shortName } from './planUnits';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { RoomPlanPage } from './RoomPlanPage';

const { server, store } = mockServerLifecycle('room-plan', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const live = createStreamEmitter(store);

const ATTIC = MOCK_IDS.atticRoom;

function renderPlan(scenario: MockScenarioName, roomId: string) {
  store.reset(scenario);
  return renderPage(`/rooms/${roomId}/plan`, { '/rooms/:roomId/plan': <RoomPlanPage /> });
}

/** Requests the page sends, as "METHOD /path" with the JSON body of writes. */
function recordRequests() {
  const seen: { method: string; path: string; body: unknown }[] = [];
  const listener = ({ request }: { request: Request }) => {
    const path = new URL(request.url).pathname;
    const entry = { method: request.method, path, body: undefined as unknown };
    seen.push(entry);
    if (request.method === 'PUT') {
      void request
        .clone()
        .json()
        .then((body: unknown) => {
          entry.body = body;
        });
    }
  };
  server.events.on('request:start', listener);
  return seen;
}

async function loaded(roomName: string) {
  await screen.findByRole('heading', { level: 1, name: 'Room plan' });
  await screen.findByText(roomName, { selector: 'p' });
}

async function openDialog(buttonName: string) {
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: buttonName }));
  return { user, dialog: await screen.findByRole('alertdialog') };
}

describe('planUnits', () => {
  it('formats metres and positions, and parses sizes into whole centimetres (RP-3, RP-5, RP-8)', () => {
    expect(formatMetres(createAppIntl('en'), 600)).toBe('6');
    expect(formatMetres(createAppIntl('en'), 435)).toBe('4.35');
    expect(formatMetres(createAppIntl('en'), 450)).toBe('4.5');
    expect(positionText(createAppIntl('en'), 120, 250)).toBe('1.2 m from the left, 2.5 m from the bottom');
    expect(positionText(createAppIntl('de'), 120, 250)).toBe('1,2 m von links, 2,5 m von unten');
    expect(positionShort(createAppIntl('en'), 120, 250)).toBe('Left 1.2 m, bottom 2.5 m');
    expect(positionShort(createAppIntl('de'), 120, 250)).toBe('Links 1,2 m, unten 2,5 m');
    expect(formatMetres(createAppIntl('de'), 435)).toBe('4,35');
    expect(parseSizeMetres('4,5')).toEqual({ ok: true, cm: 450 });
    expect(parseSizeMetres('3.255')).toEqual({ ok: true, cm: 326 });
    expect(parseSizeMetres(' ')).toEqual({ ok: false, problem: 'empty' });
    expect(parseSizeMetres('4 m')).toEqual({ ok: false, problem: 'not_a_number' });
    expect(parseSizeMetres('0.004')).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parseSizeMetres('100.01')).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parseSizeMetres('100')).toEqual({ ok: true, cm: 10_000 });
    // A negative number is out of range, not "not a number" (C4.16 review D-3).
    expect(parseSizeMetres('-2')).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parseSizeMetres('+4.5')).toEqual({ ok: true, cm: 450 });
    expect(shortName('Pergola with a long name')).toBe('Pergola with a l…');
  });
});

describe('C4.16 room plan', { timeout: 20_000 }, () => {

  // Verifies: FR-APP-006 (Failed save)
  it('RP-8, E1 keeps the dialog and the values on client and server validation errors', async () => {
    const seen = recordRequests();
    renderPlan('room-plan', ATTIC);
    await loaded('Attic');
    const { user, dialog } = await openDialog('Change size');
    expect(within(dialog).getByRole('heading', { name: 'Change size of the plan' })).toBeInTheDocument();
    const width = within(dialog).getByRole('textbox', { name: 'Width in metres' });
    const depth = within(dialog).getByRole('textbox', { name: 'Depth in metres' });
    expect(width).toHaveValue('6');
    expect(depth).toHaveValue('4');

    await user.clear(width);
    await user.type(width, '120');
    await user.clear(depth);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(within(dialog).getByText('Use a size from 0.01 m to 100 m.')).toBeInTheDocument();
    expect(within(dialog).getByText('Enter the depth.')).toBeInTheDocument();
    await waitFor(() => expect(width).toHaveFocus());
    expect(width).toHaveAttribute('aria-invalid', 'true');

    await user.clear(width);
    await user.type(width, 'wide');
    await user.type(depth, '5');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(within(dialog).getByText('Enter a number of metres, for example 4.5.')).toBeInTheDocument();
    expect(seen.some((r) => r.method === 'PUT')).toBe(false);

    // The server's 400 names /height: shown at Depth, the dialog stays with the values (E1).
    await user.clear(width);
    await user.type(width, '7');
    store.setFault(`/rooms/${ATTIC}/plan`, {
      kind: 'error',
      code: 'validation_failed',
      details: { fields: [{ field: '/height', problem: 'out_of_range' }] },
      once: true,
    });
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await within(dialog).findByText('Use a size from 0.01 m to 100 m.');
    await waitFor(() => expect(depth).toHaveFocus());
    expect(width).toHaveValue('7');
    expect(depth).toHaveValue('5');
    expect(store.getRoomPlan(ATTIC)?.width).toBe(600);
    expect(screen.getByLabelText(/^Plan of Attic, 6 m wide and 4 m deep/)).toBeInTheDocument();
  });

  // Verifies: FR-APP-007 (Cancel)
  it('RP-9 names the speakers whose positions a shrink clears, Cancel keeps the values, confirm resizes', async () => {
    renderPlan('room-plan', ATTIC);
    await loaded('Attic');
    const { user, dialog } = await openDialog('Change size');
    const width = within(dialog).getByRole('textbox', { name: 'Width in metres' });
    await user.clear(width);
    await user.type(width, '2');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const confirm = await screen.findByRole('alertdialog', { name: 'Make the plan smaller?' });
    expect(
      within(confirm).getByText(
        '1 speaker is outside the new size: Attic lamp. Its position will be cleared. It stays in Attic.',
      ),
    ).toBeInTheDocument();
    await waitFor(() => expect(within(confirm).getByRole('button', { name: 'Cancel' })).toHaveFocus());
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }));
    const back = await screen.findByRole('alertdialog', { name: 'Change size of the plan' });
    expect(within(back).getByRole('textbox', { name: 'Width in metres' })).toHaveValue('2');
    expect(store.getRoomPlan(ATTIC)?.width).toBe(600);

    await user.click(within(back).getByRole('button', { name: 'Save' }));
    const again = await screen.findByRole('alertdialog', { name: 'Make the plan smaller?' });
    await user.click(within(again).getByRole('button', { name: 'Change size' }));
    expect(await screen.findByText('Plan of Attic resized. 1 position was cleared.')).toBeInTheDocument();
    expect(store.getRoomPlan(ATTIC)?.width).toBe(200);
    expect(screen.getByLabelText(/^Plan of Attic, 2 m wide and 4 m deep/)).toBeInTheDocument();
    expect(screen.getByRole('list', { name: 'Not placed' })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Change size' })).toHaveFocus());
  });

  // Verifies: FR-PERM-004 (Hidden item looks absent)
  it('E4 a write answered 404 shows "Page not found" only when the room re-read is 404 too', async () => {
    renderPlan('room-plan', ATTIC);
    await loaded('Attic');
    // The room still answers: the dialogs close and the page shows its real state.
    store.setFault(`/rooms/${ATTIC}/plan`, { kind: 'error', code: 'not_found', once: true });
    const size = await openDialog('Change size');
    const width = within(size.dialog).getByRole('textbox', { name: 'Width in metres' });
    await size.user.clear(width);
    await size.user.type(width, '7');
    await size.user.click(within(size.dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(screen.getByRole('heading', { level: 1, name: 'Room plan' })).toBeInTheDocument();
    expect(screen.getByLabelText(/^Plan of Attic, 6 m wide and 4 m deep/)).toBeInTheDocument();

    store.setFault(`/rooms/${ATTIC}/plan`, { kind: 'error', code: 'not_found', once: true });
    // Delete plan is at the start of the size dialog's foot: the dialog closes and the confirmation opens.
    const del = await openDialog('Change size');
    await del.user.click(within(del.dialog).getByRole('button', { name: 'Delete plan' }));
    const confirmDelete = await screen.findByRole('alertdialog', { name: 'Delete the plan of Attic?' });
    await del.user.click(within(confirmDelete).getByRole('button', { name: 'Delete plan' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(screen.queryByRole('heading', { level: 1, name: 'Page not found' })).not.toBeInTheDocument();
    expect(screen.getByLabelText(/^Plan of Attic/)).toBeInTheDocument();

    // The room is gone as well: "Page not found".
    const again = await openDialog('Change size');
    const againWidth = within(again.dialog).getByRole('textbox', { name: 'Width in metres' });
    await again.user.clear(againWidth);
    await again.user.type(againWidth, '7');
    store.setFault(`/rooms/${ATTIC}`, { kind: 'error', code: 'not_found' });
    store.setFault(`/rooms/${ATTIC}/plan`, { kind: 'error', code: 'not_found' });
    await again.user.click(within(again.dialog).getByRole('button', { name: 'Save' }));
    await screen.findByRole('heading', { level: 1, name: 'Page not found', hidden: true });
  });

  it('C8 shows a failed first load with Retry, and a failed plan read inside the plan section', async () => {
    renderPlan('room-plan', ATTIC);
    store.setFault(`/rooms/${ATTIC}`, { kind: 'network', once: true });
    const user = userEvent.setup();
    const retry = await screen.findByRole('button', { name: 'Retry' });
    expect(screen.getByText("Can't reach the motif server.")).toBeInTheDocument();
    expect(screen.queryByLabelText(/^Plan of/)).not.toBeInTheDocument();
    await user.click(retry);
    await loaded('Attic');
    expect(screen.getByLabelText(/^Plan of Attic/)).toBeInTheDocument();
    cleanup();

    renderPlan('room-plan', ATTIC);
    store.setFault(`/rooms/${ATTIC}/plan`, { kind: 'network', once: true });
    await loaded('Attic');
    const section = screen.getByRole('region', { name: 'Plan' });
    const planRetry = await within(section).findByRole('button', { name: 'Retry' });
    expect(within(section).getByText("Can't reach the motif server.")).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: 'Speakers (2)' })).toBeInTheDocument();
    await user.click(planRetry);
    expect(await screen.findByLabelText(/^Plan of Attic/)).toBeInTheDocument();
  });

  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('live: a rights event removes the plan controls, and a refused save shows the reason', async () => {
    renderPlan('room-plan', ATTIC);
    await loaded('Attic');
    await live.whenOpen();
    const { user, dialog } = await openDialog('Change size');
    const width = within(dialog).getByRole('textbox', { name: 'Width in metres' });
    await user.clear(width);
    await user.type(width, '7');
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'rooms', [{ itemId: ATTIC, manage: false }]);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(
        within(screen.getByRole('alertdialog')).getAllByText(/You do not have permission to do that\./).length,
      ).toBeGreaterThan(0),
    );
    expect(within(screen.getByRole('alertdialog')).queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Close' }));
    live.changed('rights');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Change size' })).not.toBeInTheDocument());
    // Read-only: the same plan as a picture, no marker to press, no tray, no row menu.
    expect(screen.getByRole('img', { name: /^Plan of Attic/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Attic lamp, / })).not.toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Not placed' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'More actions for Attic lamp' })).not.toBeInTheDocument();
    expect(store.getRoomPlan(ATTIC)?.width).toBe(600);
    expect(screen.getByLabelText(/^Plan of Attic, 6 m wide and 4 m deep/)).toBeInTheDocument();
  });
});
