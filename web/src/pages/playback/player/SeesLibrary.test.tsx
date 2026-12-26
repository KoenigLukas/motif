import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { LIBRARY_IDS } from '../../../mock/libraryFixtures';
import { MOCK_IDS } from '../../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, renderPage, testRouter, WAIT } from '../../../test/mockApp';
import { SeesLibraryProvider, useSeesLibrary } from './SeesLibrary';

const { controls } = mockServerLifecycle('libraries-grant-use');

const nav = () => screen.getByRole('navigation', { name: 'Main' });
const library = () => within(nav()).queryByRole('link', { name: 'Library' });
const reads = () => controls.getRequestLog().filter((entry) => entry.operationId === 'listLibraries').length;

function Answer() {
  return <p data-testid="answer">{String(useSeesLibrary())}</p>;
}

/** An administrator until the button is pressed. */
function Demotion() {
  const [isAdmin, setIsAdmin] = useState(true);
  return (
    <SeesLibraryProvider isAdmin={isAdmin}>
      <Answer />
      <button type="button" onClick={() => setIsAdmin(false)}>Demote</button>
    </SeesLibraryProvider>
  );
}

describe('The Library entry', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-002, FR-APP-017
  it('stands in the navigation of a listener with Use, until the last right is taken away', async () => {
    renderMotifApp('/rooms', { scenario: 'libraries-grant-use' });
    await waitFor(() => expect(library()).toHaveAttribute('href', '/libraries'), WAIT);
    await act(() => testRouter().navigate(`/libraries/${LIBRARY_IDS.podcastsLibrary}`));
    await waitFor(() => expect(library()).toHaveAttribute('aria-current', 'page'), WAIT);

    await waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
    act(() => controls.replaceDirectGrants(MOCK_IDS.bertUser, 'libraries', []));
    await waitFor(() => expect(library()).toBeNull(), WAIT);
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-APP-017
  it('is absent and its address unknown for a user who may use no library', async () => {
    renderMotifApp('/libraries', { scenario: 'user' });
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' }, WAIT)).toBeInTheDocument();
    expect(library()).toBeNull();
  });

  // Verifies: FR-APP-002, FR-PERM-006
  it.each([
    ['keeps it for one who may still use a library', 'libraries-grant-use', 'true'],
    ['ends it for one who may use none', 'user', 'false'],
  ] as const)('needs no read for an administrator; a demotion %s', async (_what, scenario, after) => {
    renderPage('/x', { '/x': <Demotion /> }, { scenario });
    expect(await screen.findByTestId('answer', undefined, WAIT)).toHaveTextContent('true');
    expect(reads()).toBe(0);
    fireEvent.click(screen.getByRole('button', { name: 'Demote' }));
    await waitFor(() => expect(reads()).toBeGreaterThan(0), WAIT);
    await waitFor(() => expect(screen.getByTestId('answer')).toHaveTextContent(after), WAIT);
  });
});
