import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { Link } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { MediaPathTest } from '../../api';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerDetailPage } from './SpeakerDetailPage';

const { server, store } = mockServerLifecycle('speakers');

async function openKitchen(scenario: MockScenarioName) {
  store.reset(scenario);
  renderPage(`/speakers/${MOCK_IDS.kitchenSpeaker}`, { '/speakers/:speakerId/play?': <SpeakerDetailPage /> });
  await screen.findByRole('heading', { level: 1, name: 'Kitchen' });
}

function answer(response: () => Response) {
  server.use(http.post('*/speakers/:speakerId/media-path-test', response));
}

async function runTest() {
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Check' }));
}

/** The row "Check the connection". */
const row = () => screen.getByText('Check the connection').closest('li')!;

/** The row once the result is there. */
async function checked() {
  await within(row()).findByText(/^Checked /);
  return row();
}

const PASS: MediaPathTest = {
  testedAt: '2026-12-22T10:00:00Z',
  controlChannel: 'reachable',
  mediaPort: 'reachable',
  mediaClient: 'connected',
  engineVersions: 'match',
  serverEngineVersion: '0.31.0',
  nodeEngineVersion: '0.31.0',
};

describe('connection check row', { timeout: 20_000 }, () => {
  // Verifies: NFR-AUTH-003 (the media path test is offered to administrators only)
  it('is not offered to a standard user who manages the speaker', async () => {
    await openKitchen('speakers-manage');
    await screen.findByRole('radiogroup', { name: 'Output' });
    expect(screen.queryByRole('button', { name: 'Check' })).not.toBeInTheDocument();
  });

  // Verifies: NFR-AUDIO-002 (each stage is reported with what to check)
  it.each<[string, Partial<MediaPathTest>, readonly string[]]>([
    ['every stage passing', {}, ['Reachable', 'Connected', 'Same version']],
    [
      'a failed control channel',
      { controlChannel: 'unreachable', mediaPort: 'not_tested', mediaClient: 'not_tested', engineVersions: 'unknown' },
      ['Unreachable', 'Not tested', 'Unknown', 'Check that the speaker is switched on and connected to the network.'],
    ],
    [
      'a version mismatch',
      { engineVersions: 'mismatch', nodeEngineVersion: '0.27.0' },
      ['Different versions', 'Server 0.31.0, speaker 0.27.0'],
    ],
  ])('announces the result of %s', async (_name, change, texts) => {
    answer(() => HttpResponse.json({ ...PASS, ...change }));
    await openKitchen('speakers-admin');
    await runTest();
    const region = await checked();
    for (const text of texts) {
      expect(within(region).getAllByText(text, { exact: false }).length).toBeGreaterThan(0);
    }
  });

  // Verifies: NFR-AUDIO-002 (a test that could not run is reported as a failure, not as a result)
  it('shows an alert and no result when the request fails', async () => {
    answer(() => HttpResponse.error());
    await openKitchen('speakers-admin');
    await runTest();
    expect(await within(row()).findByRole('alert')).toBeInTheDocument();
    expect(within(row()).queryByText(/^Checked /)).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-003 (a 403 re-reads the account, so the card goes with the right)
  it('goes with the right when the caller is no longer an administrator', async () => {
    await openKitchen('speakers-admin');
    const button = await screen.findByRole('button', { name: 'Check' });
    store.getWorld().accountById(MOCK_IDS.lenaUser)!.isAdmin = false;
    await userEvent.setup().click(button);
    await waitFor(() => expect(screen.queryByText('Check the connection')).not.toBeInTheDocument());
    expect(screen.getByRole('heading', { level: 1, name: 'Kitchen' })).toBeInTheDocument();
  });

  // Verifies: NFR-AUDIO-002 (a result is of its moment: it is not kept when the page is left)
  it('drops the result when the page is left', async () => {
    const path = `/speakers/${MOCK_IDS.kitchenSpeaker}`;
    answer(() => HttpResponse.json(PASS));
    store.reset('speakers-admin');
    renderPage(path, {
      '/speakers': <Link to={path}>Open the speaker</Link>,
      '/speakers/:speakerId/play?': <SpeakerDetailPage />,
    });
    await runTest();
    await checked();
    const user = userEvent.setup();
    await user.click(screen.getByRole('link', { name: 'Back to Speakers' }));
    await user.click(await screen.findByRole('link', { name: 'Open the speaker' }));
    await screen.findByRole('button', { name: 'Check' });
    expect(screen.queryByText(/^Checked /)).not.toBeInTheDocument();
  });
});
