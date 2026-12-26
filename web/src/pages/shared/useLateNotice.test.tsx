import { act, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { useToast } from '../../components';
import { MOCK_IDS, MOCK_TEST_PASSWORDS } from '../../mock/scenarios';
import { useSession } from '../../session/SessionContext';
import { mockServerLifecycle, renderPage, setupUser, WAIT } from '../../test/mockApp';
import { type LateNotice, useLateNotice } from './useLateNotice';

const { controls } = mockServerLifecycle('playback');

const KITCHEN = { id: MOCK_IDS.kitchenSession, originName: 'Kitchen' };
let late: LateNotice;

function Player() {
  const own = useLateNotice();
  const [shown, setShown] = useState('');
  return (
    <button type="button" onClick={() => { late = own; own.report(KITCHEN, { variant: 'danger', title: 'It failed.' }, ({ title }) => setShown(title)); }}>
      {`Press ${shown}`}
    </button>
  );
}

function Page() {
  const { signOut, signIn } = useSession();
  const { toasts } = useToast();
  const [isOpen, setIsOpen] = useState(true);
  return (
    <>
      {isOpen ? <Player /> : null}
      <button type="button" onClick={() => setIsOpen(false)}>Leave</button>
      <button type="button" onClick={() => void signOut().then(() => signIn('Anna', MOCK_TEST_PASSWORDS.anna))}>Another login</button>
      <output>{toasts.map(({ title }) => title).join('|')}</output>
    </>
  );
}

const failsLate = () => act(async () => late.report(KITCHEN, { variant: 'danger', title: 'It failed.' }, () => undefined));

describe('useLateNotice', { timeout: 20_000 }, () => {
  async function leave() {
    const user = setupUser();
    renderPage('/x', { '*': <Page /> });
    await user.click(await screen.findByRole('button', { name: 'Press' }, WAIT));
    expect(screen.getByRole('button', { name: 'Press It failed.' })).toBeInTheDocument();
    expect(document.querySelector('output')).toHaveTextContent('');
    await user.click(screen.getByRole('button', { name: 'Leave' }));
    return user;
  }
  const output = () => document.querySelector('output')?.textContent;

  // Verifies: FR-APP-006, FR-PLAY-010
  it('speaks in place while its component is there, then as a toast, and leaves an end to the shell', async () => {
    await leave();
    await failsLate();
    await waitFor(() => expect(output()).toBe('Kitchen: It failed.'), WAIT);
    controls.endPlaybackSession(MOCK_IDS.kitchenSession);
    await failsLate();
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)));
    expect(output()).toBe('Kitchen: It failed.');
  });

  // Verifies: FR-APP-006
  it('says nothing to the next user of the tab', async () => {
    const user = await leave();
    await user.click(screen.getByRole('button', { name: 'Another login' }));
    await waitFor(() => expect(late.isSameUser()).toBe(false), WAIT);
    await failsLate();
    act(() => late.tell({ variant: 'success', title: 'Done.' }));
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)));
    expect(output()).toBe('');
  });
});
