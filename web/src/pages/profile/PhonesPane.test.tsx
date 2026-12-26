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

function rows(): HTMLElement[] {
  return within(screen.getByRole('list', { name: 'Phones' })).getAllByRole('listitem');
}

async function remove(name: string) {
  const user = setupUser();
  await user.click(await screen.findByRole('button', { name }));
  const dialog = await screen.findByRole('alertdialog');
  await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
}

describe('the Phones card of the profile', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-024 (the own phones; "Phone" without a name, no speaker the caller may not see)
  it('lists each phone with its name, speaker and last use', async () => {
    await openProfile();
    await waitFor(() => expect(rows()).toHaveLength(2));
    const [named, unnamed] = rows();
    expect(named).toHaveTextContent("Anna's iPhone");
    expect(named).toHaveTextContent(/Kitchen · Last used /);
    expect(unnamed).toHaveTextContent(/^Phone\s*Last used /);
    expect(unnamed).not.toHaveTextContent('Living room left');
    expect(within(unnamed!).getByRole('button', { name: 'Remove Phone' })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-024 (none remembered)
  it('says when a phone appears here while none is remembered', async () => {
    store.getWorld().dropPhones(() => true);
    await openProfile();
    expect(await screen.findByText('A phone appears here after it was paired for a Bluetooth playback.')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-024 (a failed read offers Retry)
  it('shows the error of a failed read and lists the phones on retry', async () => {
    store.setFault('/me/bluetooth-phones', { kind: 'error', code: 'internal_error', once: true });
    const user = setupUser();
    await openProfile();
    await user.click(await screen.findByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(rows()).toHaveLength(2));
  });

  // Verifies: FR-AUDIO-024 (a removed phone; the confirmation names what to do on the phone)
  it('confirms, then removes the phone and focuses the heading', async () => {
    const user = setupUser();
    await openProfile();
    await user.click(await screen.findByRole('button', { name: "Remove Anna's iPhone from Kitchen" }));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('The phone needs the code again on Kitchen.');
    expect(dialog).toHaveTextContent('Forget This Device');
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('Phone removed.')).toBeInTheDocument();
    await waitFor(() => expect(rows()).toHaveLength(1));
    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Phones' })).toHaveFocus());
    expect(store.getWorld().phonesOf(MOCK_IDS.annaUser).map((phone) => phone.id)).toEqual([MOCK_IDS.annaUnnamedPhone]);
  });

  // Verifies: FR-AUDIO-024 (404: the phone is gone already)
  it('says a phone was already removed and reads the list again', async () => {
    await openProfile();
    await waitFor(() => expect(rows()).toHaveLength(2));
    store.getWorld().dropPhones((phone) => phone.id === MOCK_IDS.annaPhone);
    await remove("Remove Anna's iPhone from Kitchen");
    expect(await screen.findByText('That phone was already removed.')).toBeInTheDocument();
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });
});
