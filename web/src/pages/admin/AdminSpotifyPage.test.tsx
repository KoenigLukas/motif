import { screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { findFailure, mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { AdminSpotifyPage } from './AdminSpotifyPage';
import { AdminUsersPage } from './AdminUsersPage';

const { server, store } = mockServerLifecycle('spotify-key');

function render(scenario: MockScenarioName = 'spotify-key') {
  store.reset(scenario);
  return renderPage('/admin/spotify', { '/admin/spotify': <AdminSpotifyPage /> });
}

const shown = (name: string) => screen.findByRole('switch', { name }, WAIT);

async function fillKey(user: UserEvent, scope: HTMLElement = document.body) {
  await user.type(within(scope).getByLabelText(/^Soloist key/), 'example-key');
  await user.click(within(scope).getByRole('checkbox', { name: /^I accept Spotify's terms/ }));
}

describe('Spotify administration page', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-004
  it.each([
    ['none', 'Nothing has been downloaded yet.'],
    ['downloading', 'Downloading from Spotify. This can take a few minutes.'],
    ['ready', 'Ready.'],
    ['error', "It couldn't be downloaded or started. motif tries again by itself."],
    ['expired', "It is too old to run, and a newer one couldn't be downloaded. motif tries again by itself."],
    ['unavailable', "The server can't reach the Spotify service."],
  ] as const)('tells the receiver state %s in words', async (state, words) => {
    store.reset('spotify-key');
    store.spotify.setReceiverState(state);
    renderPage('/admin/spotify', { '/admin/spotify': <AdminSpotifyPage /> });
    expect(await screen.findByText(words, undefined, WAIT)).toBeInTheDocument();
    const installed = state === 'ready' || state === 'expired';
    expect(screen.queryByText('1.4.2') !== null).toBe(installed);
    expect(screen.queryByText('Works until') !== null).toBe(installed);
  });

  // Verifies: FR-AUDIO-004
  it('asks for no key while it is unknown whether one is saved, and shows the form once the service answers', async () => {
    store.reset('spotify');
    store.spotify.setReceiverState('unavailable');
    renderPage('/admin/spotify', { '/admin/spotify': <AdminSpotifyPage /> });
    expect(await screen.findByText("The server can't reach the Spotify service.", undefined, WAIT)).toBeInTheDocument();
    expect(screen.queryByLabelText(/^Soloist key/)).toBeNull();
    store.spotify.setReceiverState('none');
    expect(await screen.findByLabelText(/^Soloist key/, undefined, { timeout: 15_000 })).toBeInTheDocument();
  });

  // Verifies: FR-OPS-002
  it('takes a key only with the terms accepted, empties the field and never shows the key', async () => {
    const user = userEvent.setup();
    const bodies: unknown[] = [];
    server.events.on('request:start', ({ request }) => {
      if (request.method === 'PUT') {
        void request.clone().json().then((body) => bodies.push(body));
      }
    });
    render('spotify');
    const field = await screen.findByLabelText(/^Soloist key/, undefined, WAIT);
    expect(field).toHaveAttribute('type', 'password');
    expect(field).toHaveAttribute('autocomplete', 'off');
    await user.type(field, 'example-key');
    await user.click(screen.getByRole('button', { name: 'Save key' }));
    expect(screen.getByText('Accept the terms to continue.')).toBeInTheDocument();
    expect(bodies).toHaveLength(0);

    // A refusal stands in the form, and the field is empty again.
    server.use(http.put('*/spotify/key', () => createErrorResponse('spotify_unavailable'), { once: true }));
    await user.click(screen.getByRole('checkbox', { name: /^I accept/ }));
    await user.click(screen.getByRole('button', { name: 'Save key' }));
    expect(await findFailure("The Spotify service isn't ready yet.")).toBeInTheDocument();
    expect(field).toHaveValue('');

    await user.type(field, 'example-key');
    await user.click(screen.getByRole('button', { name: 'Save key' }));
    expect(await screen.findByText(/^Downloading from Spotify/, undefined, WAIT)).toBeInTheDocument();
    expect(await screen.findByText('Ready.', undefined, WAIT)).toBeInTheDocument();
    expect(bodies.at(-1)).toEqual({ key: 'example-key', acceptTerms: true });
    expect(document.body.innerHTML).not.toContain('example-key');
    server.events.removeAllListeners();
  });

  // Verifies: FR-AUDIO-004
  it('replaces and removes the key in dialogs that keep a failure', async () => {
    const user = userEvent.setup();
    render();
    await user.click(await screen.findByRole('button', { name: 'Replace key' }, WAIT));
    const replace = await screen.findByRole('alertdialog', { name: 'Replace the Soloist key' });
    await fillKey(user, replace);
    await user.click(within(replace).getByRole('button', { name: 'Save key' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(), WAIT);

    server.use(http.delete('*/spotify/key', () => createErrorResponse('spotify_unavailable'), { once: true }));
    await user.click(screen.getByRole('button', { name: 'Remove key' }));
    const remove = await screen.findByRole('alertdialog', { name: 'Remove the Soloist key?' });
    expect(remove).toHaveTextContent('all Spotify sign-ins are removed');
    await user.click(within(remove).getByRole('button', { name: 'Remove key' }));
    expect(await within(remove).findByText("The Spotify service isn't ready yet.", undefined, WAIT)).toBeInTheDocument();
    await user.click(within(remove).getByRole('button', { name: 'Remove key' }));
    expect(await screen.findByRole('button', { name: 'Save key' }, WAIT)).toBeInTheDocument();
    expect(screen.getByText('Your choice takes effect once a key is set.')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-004
  it('asks before hiding a speaker that plays from Spotify, and only then', async () => {
    const user = userEvent.setup();
    render();
    const deck = await shown('Show speaker Deck in Spotify');
    expect(deck.closest('li')).toHaveTextContent('Playing from Spotify');
    expect((await shown('Show room Living room in Spotify')).closest('li')).toHaveTextContent('Hidden while in use');
    expect((await shown('Show speaker Living room left in Spotify')).closest('li')).toHaveTextContent('Hidden while offline');
    await user.click(deck);
    const dialog = await screen.findByRole('alertdialog', { name: 'Hide Deck?' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(deck).toBeChecked();
    await user.click(deck);
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Hide' }));
    await waitFor(() => expect(deck).not.toBeChecked(), WAIT);
    await waitFor(() => expect(store.spotify.settings().targets.map((entry) => entry.target.id)).not.toContain(MOCK_IDS.deckSpeaker), WAIT);

    const kitchen = await shown('Show speaker Kitchen in Spotify');
    await user.click(kitchen);
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(kitchen).not.toBeChecked();
  });

  // Verifies: FR-AUDIO-004
  it('shows the wish at once and goes back when the server refuses it', async () => {
    const user = userEvent.setup();
    let answer: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.put('*/rooms/:roomId/spotify-visibility', async () => {
        await held;
        return createErrorResponse('internal_error');
      }),
    );
    render();
    const patio = await shown('Show room Patio in Spotify');
    await user.click(patio);
    expect(patio).toBeChecked();
    answer();
    await waitFor(() => expect(patio).not.toBeChecked(), WAIT);
    expect(await findFailure()).toBeInTheDocument();
  });

  // Verifies: FR-OPS-002
  it('is Page not found, with no tab anywhere, on a server without the experiment', async () => {
    render('rooms-admin');
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' }, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Spotify (experimental)' })).not.toBeInTheDocument();
    expect(screen.queryByRole('switch')).not.toBeInTheDocument();
  });

  // Verifies: FR-OPS-002
  it('has its tab on the other administration pages only when the experiment is on', async () => {
    store.reset('spotify');
    renderPage('/admin/users', { '/admin/users': <AdminUsersPage /> });
    expect(await screen.findByRole('link', { name: 'Spotify (experimental)' }, WAIT)).toHaveAttribute('href', '/admin/spotify');
  });
});
