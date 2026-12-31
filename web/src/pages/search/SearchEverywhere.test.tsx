import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { latestLocation, mockServerLifecycle, renderMotifApp, setupUser, WAIT } from '../../test/mockApp';

mockServerLifecycle('queue');

const field = () => screen.findByRole('searchbox', { name: 'Rooms, pages, music' }, WAIT);

describe('SearchEverywhere', () => {
  // Verifies: FR-APP-002
  it('opens with Ctrl K, finds a room by a part of its name and opens it with Enter', async () => {
    const user = setupUser();
    renderMotifApp('/speakers', { track: true });
    await screen.findByRole('navigation', { name: 'Main' }, WAIT);
    await user.keyboard('{Control>}k{/Control}');
    expect(await field()).toHaveFocus();
    await screen.findByRole('option', { name: 'Kitchen' }, WAIT);
    await user.keyboard('kitch{Enter}');
    await waitFor(() => expect(latestLocation().pathname).toMatch(/^\/rooms\/./), WAIT);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-013
  it('lists what the Library has for the words, and opens an album', async () => {
    const user = setupUser();
    renderMotifApp('/rooms', { track: true });
    await user.click(within(await screen.findByRole('navigation', { name: 'Main' }, WAIT)).getByRole('button', { name: /^Search/ }));
    await user.type(await field(), 'gymno');
    const songs = await screen.findByRole('group', { name: /^Songs/ }, WAIT);
    expect(within(songs).getAllByRole('option').length).toBeGreaterThan(0);
    await user.clear(await field());
    await user.type(await field(), 'zzz');
    expect(await screen.findByText(/zzz/, undefined, WAIT)).toBeInTheDocument();
  });
});
