import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, setupUser } from '../../test/mockApp';
import { AdminPendingSpeakersPage } from './AdminPendingSpeakersPage';

const { server, store } = mockServerLifecycle('pending-several');

const live = createStreamEmitter(store);
const GATE = 'Switch on "Both keys match" once you have compared them.';

function renderPendingPage(scenario: MockScenarioName = 'pending-several') {
  store.reset(scenario);
  return renderPage('/admin/pending-speakers', { '/admin/pending-speakers': <AdminPendingSpeakersPage /> });
}

async function open(scenario?: MockScenarioName) {
  renderPendingPage(scenario);
  await screen.findByRole('heading', { level: 1, name: 'Administration' });
}

async function openSheet(user: UserEvent, name: string) {
  await screen.findByRole('button', { name: `Add ${name}` });
  await user.click(screen.getByRole('button', { name: `Add ${name}` }));
  return within(await screen.findByRole('dialog', { name: `Add ${name}` }));
}

async function fillSheet(
  user: UserEvent,
  sheet: ReturnType<typeof within>,
  code: string,
  name: string,
  tick = true,
) {
  if (tick) {
    await user.click(sheet.getByRole('switch', { name: 'Both keys match' }));
  }
  await user.type(sheet.getByLabelText('Pairing code'), code);
  await user.type(sheet.getByRole('textbox', { name: /^Name/ }), name);
}

describe('C3.8 pending speakers and adoption', { timeout: 25_000 }, () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  // Verifies: ADR 0015 (D-126) (explicit fingerprint match check), FR-DISC-002 (Adoption requires the check, AD-5)
  it('keeps Add speaker disabled until Both keys match is switched on and masks the code', async () => {
    const user = setupUser();
    await open();
    const sheet = await openSheet(user, 'pi-patio');
    const adopt = sheet.getByRole('button', { name: 'Add speaker' });
    expect(adopt).toBeDisabled();
    expect(sheet.getByText(GATE)).toBeInTheDocument();
    expect(sheet.getByText("Key of this speaker")).toBeInTheDocument();
    expect(sheet.getByText('Key of this server')).toBeInTheDocument();
    // The two keys on the page differ from each other: each has its counterpart on the speaker.
    const compare = sheet.getByText("The speaker shows both keys during its setup. Compare each one with the speaker's screen.");
    expect(compare.compareDocumentPosition(sheet.getByText('Key of this speaker'))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(sheet.getByText(/^If one differs from what the speaker shows, don't add the speaker:/)).toBeInTheDocument();
    const code = sheet.getByLabelText('Pairing code');
    expect(code).toHaveAttribute('type', 'password');
    await user.click(sheet.getByRole('button', { name: 'Show pairing code' }));
    expect(code).toHaveAttribute('type', 'text');
    await user.click(sheet.getByRole('switch', { name: 'Both keys match' }));
    expect(adopt).toBeEnabled();
    // E10 / Q1: the tick is never remembered; a reopened sheet starts switched off.
    await user.click(sheet.getByRole('button', { name: 'Cancel' }));
    const again = await openSheet(user, 'pi-patio');
    expect(again.getByRole('switch', { name: 'Both keys match' })).not.toBeChecked();
  });

  // Verifies: FR-DISC-002 (Adoption requires a unique speaker name: still pending, retry with the same code succeeds)
  it('keeps the code after name_taken and succeeds with a new name', async () => {
    const user = setupUser();
    await open();
    const sheet = await openSheet(user, 'pi-kitchen');
    await fillSheet(user, sheet, '7KQ2-M9XD', 'Kitchen');
    await user.click(sheet.getByRole('button', { name: 'Add speaker' }));
    expect(
      await sheet.findByText("A speaker called 'Kitchen' already exists. Choose a different name."),
    ).toBeInTheDocument();
    expect(sheet.getByLabelText('Pairing code')).toHaveValue('7KQ2-M9XD');
    const name = sheet.getByRole('textbox', { name: /^Name/ });
    await user.clear(name);
    await user.type(name, 'Kitchen left');
    await user.click(sheet.getByRole('button', { name: 'Add speaker' }));
    expect(await screen.findByText('Kitchen left is added. Connecting.')).toBeInTheDocument();
  });

  // Verifies: FR-APP-006 (client checks: nothing is sent for an empty name or code)
  it('checks the fields on the client before sending', async () => {
    const user = setupUser();
    await open();
    const sheet = await openSheet(user, 'pi-patio');
    await user.click(sheet.getByRole('switch', { name: 'Both keys match' }));
    await user.click(sheet.getByRole('button', { name: 'Add speaker' }));
    expect(sheet.getByText('Enter the pairing code.')).toBeInTheDocument();
    expect(sheet.getByText('Enter a name.')).toBeInTheDocument();
    await user.type(sheet.getByLabelText('Pairing code'), 'B4TN-5RHW');
    await user.type(sheet.getByRole('textbox', { name: /^Name/ }), 'x'.repeat(101));
    await user.click(sheet.getByRole('button', { name: 'Add speaker' }));
    expect(sheet.getByText('Use at most 100 characters.')).toBeInTheDocument();
  });

  // Verifies: FR-APP-009 (E4: another administrator handled it; typed values stay until the sheet closes)
  it('says another administrator handled the speaker when it leaves while the sheet is open', async () => {
    const user = setupUser();
    await open();
    const sheet = await openSheet(user, 'pi-patio');
    await user.type(sheet.getByLabelText('Pairing code'), 'B4TN-5RHW');
    store.removePendingSpeaker(MOCK_IDS.pendingPatio, true);
    act(() => live.changed('pendingSpeaker', MOCK_IDS.pendingPatio));
    expect(await sheet.findByText('Another administrator has already handled this speaker.')).toBeInTheDocument();
    expect(sheet.getByLabelText('Pairing code')).toHaveValue('B4TN-5RHW');
    expect(sheet.getByRole('button', { name: 'Add speaker' })).toBeDisabled();
  });

  // Verifies: FR-DISC-002 (E3: unknown room is a validation_failed on /roomId; room reset, rooms re-read)
  it('marks the room field on validation_failed for /roomId, resets it and re-reads rooms', async () => {
    const user = setupUser();
    await open();
    const roomReads: string[] = [];
    server.events.on('request:start', ({ request }) => {
      const url = new URL(request.url);
      if (request.method === 'GET' && url.pathname.endsWith('/rooms')) {
        roomReads.push(url.pathname);
      }
    });
    const sheet = await openSheet(user, 'pi-patio');
    await fillSheet(user, sheet, 'B4TN-5RHW', 'Terrace');
    await waitFor(() => expect(sheet.getByRole('button', { name: /Room/ })).toBeEnabled());
    await user.click(sheet.getByRole('button', { name: /Room/ }));
    const options = await screen.findAllByRole('option');
    const room = options.find((option) => option.textContent !== 'No room')!;
    await user.click(room);
    const before = roomReads.length;
    store.setFault(`/pending-speakers/${MOCK_IDS.pendingPatio}/adopt`, {
      kind: 'error',
      code: 'validation_failed',
      details: { fields: [{ field: '/roomId', problem: 'unknown' }] },
      once: true,
    });
    await user.click(sheet.getByRole('button', { name: 'Add speaker' }));
    expect(
      await sheet.findByText('That room no longer exists. Pick another or choose No room.'),
    ).toBeInTheDocument();
    expect(sheet.getByRole('button', { name: /Room/ })).toHaveTextContent('No room');
    await waitFor(() => expect(roomReads.length).toBeGreaterThan(before));
    expect(sheet.getByLabelText('Pairing code')).toHaveValue('B4TN-5RHW');
  });
});
