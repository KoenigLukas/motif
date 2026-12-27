import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';

const { store, controls } = mockServerLifecycle('queue');

function renderApp(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  controls.endPlaybackSession(MOCK_IDS.kitchenSession);
  renderMotifApp(path);
}

describe('Covers in the playback bar and the session view', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-021, FR-APP-016
  it('shows the announced cover of the current file in the bar and in the session view', async () => {
    // The bar leaves out the session whose page is open (PB-1), so it is read from another page.
    renderApp('queue-covers', '/rooms');
    const region = await screen.findByRole('region', { name: 'Now playing' }, WAIT);
    await waitFor(() => expect(region.querySelector('img[src*="/covers/"]')).not.toBeNull(), WAIT);
    const img = region.querySelector('img')!;
    const barSrc = img.getAttribute('src');
    expect(barSrc).toMatch(/^\/api\/v1\/libraries\/[^/]+\/covers\/[^/?]+\?size=small$/);
    // D-228: the title and artist of the current file replace its name in the bar.
    expect(within(region).getByText('Morning Light')).toBeTruthy();
    expect(within(region).getByText('The Mock Quartet')).toBeTruthy();
    await userEvent.setup().click(await within(region).findByRole('link', { name: /Patio/ }, WAIT));
    const art = await waitFor(() => {
      const found = screen.getByRole('main').querySelector('[data-player] > * > [data-session-cover] img');
      expect(found).toBeTruthy();
      return found!;
    }, WAIT);
    const view = document.querySelector('[data-region="file-now-playing"]')!;
    // The large cover of the view asks for the stored picture.
    expect(art.getAttribute('src')).toBe(barSrc!.replace('?size=small', ''));
    expect(art.className).toContain('large');
    // Now playing: the title, the artist as a second line; the queue row of the next song likewise.
    expect(within(view as HTMLElement).getByText('Morning Light')).toBeTruthy();
    expect(within(view as HTMLElement).getByText('The Mock Quartet')).toBeTruthy();
    expect(await screen.findByRole('row', { name: /Evening Tide/ }, WAIT)).toHaveTextContent('The Mock Quartet · Uploads / Album');
  });

  // Verifies: FR-AUDIO-021
  it('shows no cover and requests none when the session announces none', async () => {
    renderApp('queue', `/playback/${MOCK_IDS.patioFileSession}`);
    await waitFor(() => expect(document.querySelector('[data-region="file-now-playing"]')).not.toBeNull(), WAIT);
    expect(document.querySelector('img')).toBeNull();
    // QU-2: the session view draws the hills of the place (ADR 0144).
    await waitFor(() => expect(document.querySelector('[data-player] [data-session-cover] [data-place-hills]')).not.toBeNull(), WAIT);
  });
});
