import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, setupUser } from '../../test/mockApp';
import { ProfilePage } from './ProfilePage';

const { store } = mockServerLifecycle('profile-rights');

async function openProfile() {
  renderPage('/profile', { '/profile': <ProfilePage /> });
  await screen.findByRole('heading', { level: 2, name: 'Phones' });
}

async function askToRemove() {
  const user = setupUser();
  await user.click(await screen.findByRole('button', { name: 'Remove Home Assistant' }));
  const dialog = await screen.findByRole('alertdialog');
  return { user, dialog };
}

function card(): HTMLElement | null {
  return screen.queryByRole('heading', { level: 2, name: 'Connected programs' });
}

describe('the Connected programs card of the profile', { timeout: 20_000 }, () => {
  // Verifies: FR-AUTH-017, FR-APP-005 (the own programs with their times)
  it('lists a connected program with the note on rights and password', async () => {
    await openProfile();
    const list = await screen.findByRole('list', { name: 'Connected programs' });
    expect(within(list).getByRole('listitem')).toHaveTextContent(/^Home Assistant\s*Connected .+ · Last used /);
    expect(screen.getByText('They control music with your rights. A new password does not disconnect them.')).toBeInTheDocument();
  });

  // Verifies: FR-AUTH-017, FR-APP-006 (removed only after the server confirmed it)
  it('confirms, removes the last program and takes the card away', async () => {
    await openProfile();
    const { user, dialog } = await askToRemove();
    expect(dialog).toHaveTextContent(
      'Home Assistant can no longer control music until you connect it again. Music that plays goes on.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('Program removed.')).toBeInTheDocument();
    await waitFor(() => expect(card()).not.toBeInTheDocument());
    expect(store.getWorld().deviceTokensOf(MOCK_IDS.annaUser)).toEqual([]);
  });

  // Verifies: FR-APP-006 (a refused removal keeps the program)
  it('keeps the program and says why when the removal is refused', async () => {
    store.setFault(`/me/device-tokens/${MOCK_IDS.annaProgram}`, { kind: 'error', code: 'internal_error', once: true });
    await openProfile();
    const { user, dialog } = await askToRemove();
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
    expect(await within(dialog).findByRole('alert')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(card()).toBeInTheDocument();
    expect(store.getWorld().deviceTokensOf(MOCK_IDS.annaUser)).toHaveLength(1);
  });

  // Verifies: FR-AUTH-017 (404: the program is gone already)
  it('says a program was already removed', async () => {
    await openProfile();
    const { user, dialog } = await askToRemove();
    store.getWorld().dropDeviceTokens(() => true);
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('That program was already removed.')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Connected programs' })).not.toBeInTheDocument());
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-005 (no program, no card)
  it('has no card while no program is connected', async () => {
    store.getWorld().dropDeviceTokens(() => true);
    await openProfile();
    await screen.findByRole('list', { name: 'Phones' });
    expect(card()).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-006 (a failed read is told and offers Retry)
  it('shows the error of a failed read and lists the program on retry', async () => {
    store.setFault('/me/device-tokens', { kind: 'error', code: 'internal_error', once: true });
    const user = setupUser();
    await openProfile();
    await user.click(await screen.findByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('list', { name: 'Connected programs' })).toBeInTheDocument();
  });
});
