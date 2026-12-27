import { useState, type ReactNode } from 'react';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestRouter } from '../../test/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider, useSession } from '../../session/SessionContext';
import { LibraryBrowserPane, type PaneChoice } from './LibraryBrowserPane';
import { mockServerLifecycle, WAIT } from '../../test/mockApp';

const { server } = mockServerLifecycle('libraries-user', {
  beforeAll: () => {
    server.events.on('request:start', ({ request }) => {
      if (/\/libraries\/[^/]+\/items/.test(request.url)) {
        urls.push(request.url);
      }
    });
  },
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

const urls: string[] = [];
beforeEach(() => {
  urls.length = 0;
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(2000);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(64);
});
function Gate({ children }: { children: ReactNode }) {
  const { bootPhase } = useSession();
  return bootPhase === 'authenticated' ? <>{children}</> : null;
}

const grid = (name: string) => screen.findByRole('grid', { name }, WAIT);
const names = (g: HTMLElement) =>
  within(g)
    .getAllByRole('row')
    .map((row) => row.getAttribute('aria-label') ?? '');

function Host({ onChoose }: { readonly onChoose: ((choice: PaneChoice | null) => void) | undefined }) {
  const [choice, setChoice] = useState<PaneChoice | null>(null);
  return (
    <>
      <LibraryBrowserPane
        mode="start"
        choice={choice}
        onChoose={(next) => {
          setChoice(next);
          onChoose?.(next);
        }}
      />
      <output>{`chosen: ${choice?.name ?? 'nothing'}`}</output>
    </>
  );
}

async function openRock(onChoose?: (choice: PaneChoice | null) => void) {
  const user = userEvent.setup();
  render(
    <TestRouter>
      <SessionProvider readinessPollMs={30}>
        <Gate>
          <Host onChoose={onChoose} />
        </Gate>
      </SessionProvider>
    </TestRouter>,
  );
  await user.click(await screen.findByText('Music', undefined, WAIT));
  await user.click(await screen.findByRole('button', { name: 'Open Rock' }, WAIT));
  await grid('Songs in Rock');
  return user;
}

async function pickSort(user: ReturnType<typeof userEvent.setup>, label: string) {
  await user.click(screen.getByRole('button', { name: /Sort by/ }));
  await user.click(await screen.findByRole('option', { name: label }));
}

describe('LibraryBrowserPane sort (BL-6a)', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-020
  it('shows Sort by Default, reads without sort, then re-reads the open folder with sort', async () => {
    const user = await openRock();
    expect(screen.getByRole('button', { name: /Sort by/ }).textContent).toContain('My order');
    expect(urls.at(-1)).not.toContain('sort=');
    const before = urls.length;
    await pickSort(user, 'Newest');
    await waitFor(() => expect(urls.length).toBeGreaterThan(before), WAIT);
    expect(urls.at(-1)).toContain('sort=newest');
    expect(await screen.findByText('Sorted by newest first.', undefined, WAIT)).toBeTruthy();
    await waitFor(() => {
      expect(names(screen.getByRole('grid', { name: 'Songs in Rock' })).join('|')).toMatch(/^Audio file, Stadium Lights/);
    }, WAIT);
  });

  // Verifies: FR-AUDIO-020
  it('a chosen song stays chosen in another order, and keeps it when another folder is sorted', async () => {
    const choices: (PaneChoice | null)[] = [];
    const user = await openRock((choice) => choices.push(choice));
    await user.click(screen.getByText('Night Drive.ogg'));
    await pickSort(user, 'Name');
    await screen.findByText('Sorted by name.', undefined, WAIT);
    await waitFor(() => expect(screen.getByRole('row', { name: 'Audio file, Night Drive.ogg, selected' })).toBeTruthy(), WAIT);
    expect(screen.getByText('chosen: Night Drive.ogg')).toBeTruthy();
    await user.click(screen.getAllByRole('link', { name: 'Music' })[0]!);
    await screen.findByRole('grid', { name: 'Songs in Music' }, WAIT);
    await pickSort(user, 'Newest');
    await screen.findByText('Sorted by newest first.', undefined, WAIT);
    expect(choices.at(-1)).toMatchObject({ name: 'Night Drive.ogg', sort: 'name' });
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-020
  it('reports the sort with a folder choice, and the first file follows the sort', async () => {
    const choices: (PaneChoice | null)[] = [];
    const user = await openRock((choice) => choices.push(choice));
    await pickSort(user, 'Newest');
    await waitFor(() => expect(choices.at(-1)).toMatchObject({ kind: 'folder', sort: 'newest', firstFileName: 'Stadium Lights.m4a' }), WAIT);
  });

  // Verifies: FR-AUDIO-020, NFR-APP-002
  it('BUG-038 the late return to the folder just left does not take the focus from the sort', async () => {
    const user = await openRock();
    await user.click(screen.getAllByRole('link', { name: 'Music' })[0]!);
    // Opened at once, while the list with the folder may still be on its way.
    for (const [label, sort] of [['Name', 'name'], ['Newest', 'newest']] as const) {
      await pickSort(user, label);
      await waitFor(() => expect(urls.at(-1)).toContain(`sort=${sort}`), WAIT);
      await waitFor(() => expect(screen.getByRole('grid', { name: 'Songs in Music' }).closest('[aria-busy="true"]')).toBeNull(), WAIT);
    }
    expect(screen.getByRole('row', { name: 'Rock' })).not.toHaveFocus();
  });
});
