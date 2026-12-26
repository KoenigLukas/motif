import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerLogsPage } from './SpeakerLogsPage';

const { server, store } = mockServerLifecycle('speakers-admin', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const KITCHEN = MOCK_IDS.kitchenSpeaker;

let requests: string[] = [];

function renderLogs(scenario: MockScenarioName, id: string, setup?: () => void) {
  store.reset(scenario);
  setup?.();
  requests = [];
  server.events.on('request:start', ({ request }) => {
    requests.push(new URL(request.url).pathname + new URL(request.url).search);
  });
  return renderPage(`/speakers/${id}/logs`, { '/speakers/:speakerId/logs': <SpeakerLogsPage /> });
}

const heading = (name: string) => screen.findByRole('heading', { level: 1, name });

describe('C3.7 speaker logs', { timeout: 20_000 }, () => {

  // Verifies: FR-APP-015 (Log content is displayed as text)
  it('renders a line with markup as plain text', async () => {
    renderLogs('speakers-admin', KITCHEN);
    const region = await screen.findByRole('list', { name: 'Log lines of Kitchen' });
    expect(region).toHaveTextContent('output <b>analog</b> underrun (3 frames)');
    expect(region.querySelector('b')).toBeNull();
  });

  // Verifies: FR-APP-015 (Refresh and line count read again; no stream for logs)
  it('reads again on Refresh and on a changed line count', async () => {
    const user = userEvent.setup();
    renderLogs('speakers-admin', KITCHEN);
    await screen.findByRole('list', { name: 'Log lines of Kitchen' });
    const before = requests.filter((path) => path.includes('/logs')).length;
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() =>
      expect(requests.filter((path) => path.includes('/logs')).length).toBe(before + 1),
    );
    await user.click(screen.getByRole('button', { name: /Line count/ }));
    await user.click(await screen.findByRole('option', { name: '100 lines' }));
    await waitFor(() => expect(requests.some((path) => path.endsWith('/logs?limit=100'))).toBe(true));
  });

  // Verifies: FR-APP-015 (SK-25, SK-26: the newest line is in view after every read, and the keys reach the lines)
  it('stands at the newest line when it opens and after Refresh', async () => {
    const user = userEvent.setup();
    const height = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(5000);
    try {
      renderLogs('speakers-admin', KITCHEN);
      const lines = await screen.findByRole('region', { name: 'Log lines of Kitchen' });
      expect(lines.scrollTop).toBe(5000);
      expect(lines).toHaveAttribute('tabindex', '0');
      lines.scrollTop = 10;
      await user.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() => expect(lines.scrollTop).toBe(5000));
    } finally {
      height.mockRestore();
    }
  });

  // Verifies: FR-APP-015 (The retrieval bound is enforced by the server; E13 text, lines stay)
  it('shows the E13 text on a 400 answer and keeps the lines shown', async () => {
    const user = userEvent.setup();
    renderLogs('speakers-admin', KITCHEN);
    await screen.findByRole('list', { name: 'Log lines of Kitchen' });
    store.setFault(`/speakers/${KITCHEN}/logs`, {
      kind: 'error',
      code: 'invalid_request',
      once: true,
    });
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(
      await screen.findByText(
        "The server can't return that many lines at once. Choose fewer lines and refresh.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('list', { name: 'Log lines of Kitchen' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-015 (Administrator rights are checked again: a 403 on Refresh clears the lines)
  it('clears the lines, shows Page not found and re-reads Me when Refresh is answered with 403', async () => {
    const user = userEvent.setup();
    renderLogs('speakers-admin', KITCHEN);
    await screen.findByRole('list', { name: 'Log lines of Kitchen' });
    const meBefore = requests.filter((path) => path.endsWith('/me')).length;
    store.setFault(`/speakers/${KITCHEN}/logs`, { kind: 'error', code: 'forbidden', once: true });
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await heading('Page not found');
    expect(screen.queryByRole('list', { name: /Log lines/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/permission denied/)).not.toBeInTheDocument();
    await waitFor(() =>
      expect(requests.filter((path) => path.endsWith('/me')).length).toBeGreaterThan(meBefore),
    );
  });
});
