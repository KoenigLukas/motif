import { cleanup, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../../test/mockApp';

const { store } = mockServerLifecycle('queue-covers');
beforeEach(() => {
  window.localStorage.clear();
  window.sessionStorage.clear();
});

const marks = () => [...document.querySelectorAll('[data-icon="playing"]')];

/** The hills stand for a playback without a cover, in place of the mark; they rest while it is paused (ADR 0144). */
const movingHills = () => [...document.querySelectorAll('[data-place-hills][data-active]')];

/** Every page that draws the mark of what plays, with the playback bar around it. */
const PAGES = [
  ['Home', '/rooms'],
  ['a room', `/rooms/${MOCK_IDS.patioRoom}`],
  ['Library', '/libraries'],
  ['Speakers', '/speakers'],
  ['Playing', '/playback'],
  ['a playback', `/playback/${MOCK_IDS.patioFileSession}`],
] as const;

describe('the mark of what plays (ADR 0160)', { timeout: 40_000 }, () => {
  // Verifies: FR-APP-016, FR-PLAY-007
  it.each(PAGES)('moves on %s while music sounds and is gone while all of it is paused', async (_name, path) => {
    store.reset('queue-covers');
    renderMotifApp(path);
    await screen.findByRole('main', undefined, WAIT);
    await waitFor(() => expect([...marks(), ...movingHills()]).not.toEqual([]), WAIT);
    for (const mark of marks()) expect(mark).toHaveAttribute('data-active');
    cleanup();

    store.reset('queue-covers');
    for (const session of store.getPlaybackSessions()) session.sourceStatus = 'paused';
    renderMotifApp(path);
    await screen.findByRole('main', undefined, WAIT);
    await waitFor(() => expect(document.querySelector('[data-session-cover], [data-lit]')).not.toBeNull(), WAIT);
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect([...marks(), ...movingHills()]).toEqual([]);
  });
});
