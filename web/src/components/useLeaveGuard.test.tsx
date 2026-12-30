import { act, cleanup, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Link, Route, Routes, useNavigate, type Blocker } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { mockServerLifecycle, testRouter } from '../test/mockApp';
import { TestRouter } from '../test/router';
import { useLeaveAnswer, useLeaveGuard } from './useLeaveGuard';

mockServerLifecycle('user-groups-admin');

function Page({ dirty }: { readonly dirty: boolean }) {
  const guard = useLeaveGuard(dirty, 'Your changes to the members of Kids are not saved.');
  const navigate = useNavigate();
  return (
    <div>
      <h1>Editor</h1>
      <Link to="/elsewhere">Elsewhere</Link>
      <a href="https://example.org/x">External</a>
      <a href="/elsewhere" target="_blank" rel="noreferrer">
        New tab
      </a>
      {/* The session's sign-out navigation (SessionContext): to the sign-in screen, replacing. */}
      <button type="button" onClick={() => void navigate('/signin', { replace: true })}>
        Sign out
      </button>
      {guard}
    </div>
  );
}

/** The editor at /editor with /previous behind it in the history, so Back has somewhere to go. */
function renderPage(dirty: boolean) {
  return render(
    <TestRouter initialEntries={['/previous', '/editor']}>
      <Routes>
        <Route path="/editor" element={<Page dirty={dirty} />} />
        <Route path="/elsewhere" element={<h1>Elsewhere page</h1>} />
        <Route path="/previous" element={<h1>Previous page</h1>} />
        <Route path="/signin" element={<h1>Sign in</h1>} />
      </Routes>
    </TestRouter>,
  );
}

/** The browser Back button. */
function goBack() {
  act(() => {
    void testRouter().navigate(-1);
  });
}


// Verifies: FR-APP-007
describe('useLeaveGuard (CD4 Q4)', () => {
  it('asks "Leave without saving?" on an in-app link while dirty, and Stay keeps the page', async () => {
    const user = userEvent.setup();
    renderPage(true);
    await user.click(screen.getByRole('link', { name: 'Elsewhere' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Leave without saving?' });
    expect(dialog).toHaveTextContent('Your changes to the members of Kids are not saved.');
    expect(screen.getByRole('button', { name: 'Stay' })).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'Stay' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(screen.getByRole('heading', { name: 'Editor' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-007
  it('takes only the first answer when both buttons are pressed before the dialog has gone', () => {
    const blocked = { state: 'blocked', reset: vi.fn(), proceed: vi.fn() } as unknown as Blocker;
    const { result } = renderHook(() => useLeaveAnswer(blocked));
    const cancelUploads = vi.fn();
    result.current.stay();
    result.current.leave(cancelUploads);
    result.current.stay();
    expect(blocked.reset).toHaveBeenCalledOnce();
    expect(blocked.proceed).not.toHaveBeenCalled();
    expect(cancelUploads).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-007 (UD-6: "the back button")
  it('asks on the browser Back button while dirty; Stay keeps the page, Leave goes back', async () => {
    const user = userEvent.setup();
    renderPage(true);
    goBack();
    const dialog = await screen.findByRole('alertdialog', { name: 'Leave without saving?' });
    expect(screen.getByRole('button', { name: 'Stay' })).toHaveFocus();
    await user.click(within(dialog).getByRole('button', { name: 'Stay' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(screen.getByRole('heading', { name: 'Editor' })).toBeInTheDocument();
    expect(testRouter().state.location.pathname).toBe('/editor');
    goBack();
    await user.click(await screen.findByRole('button', { name: 'Leave' }));
    expect(await screen.findByRole('heading', { name: 'Previous page' })).toBeInTheDocument();
    expect(testRouter().state.location.pathname).toBe('/previous');
  });

  it('does not ask when nothing is unsaved', async () => {
    const user = userEvent.setup();
    renderPage(false);
    await user.click(screen.getByRole('link', { name: 'Elsewhere' }));
    expect(await screen.findByRole('heading', { name: 'Elsewhere page' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-005 (permissions.md: signed_out discards edits without the leave guard)
  it('lets the sign-out navigation through while dirty', async () => {
    const user = userEvent.setup();
    renderPage(true);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('leaves modifier clicks, new-tab links and external links alone', async () => {
    const user = userEvent.setup();
    renderPage(true);
    await user.keyboard('{Control>}');
    await user.click(screen.getByRole('link', { name: 'Elsewhere' }));
    await user.keyboard('{/Control}');
    await user.click(screen.getByRole('link', { name: 'New tab' }));
    const external = screen.getByRole('link', { name: 'External' });
    external.addEventListener('click', (event) => event.preventDefault());
    await user.click(external);
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('registers beforeunload only while dirty', () => {
    const add = vi.spyOn(window, 'addEventListener');
    const remove = vi.spyOn(window, 'removeEventListener');
    const view = renderPage(false);
    expect(add.mock.calls.some(([type]) => type === 'beforeunload')).toBe(false);
    view.unmount();
    renderPage(true);
    expect(add.mock.calls.some(([type]) => type === 'beforeunload')).toBe(true);
    cleanup();
    expect(remove.mock.calls.some(([type]) => type === 'beforeunload')).toBe(true);
    add.mockRestore();
    remove.mockRestore();
  });
});
