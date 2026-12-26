import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ConfirmDialog } from './ConfirmDialog';

function Host({
  blockedAlert = null,
  onConfirm,
}: {
  blockedAlert?: { title: string; body?: string } | null;
  onConfirm: () => void;
}) {
  return (
    <ConfirmDialog
      isOpen
      title="Delete?"
      description="This cannot be undone."
      confirmLabel="Delete it"
      cancelLabel={blockedAlert ? 'Close' : 'Cancel'}
      blockedAlert={blockedAlert}
      onConfirm={onConfirm}
      onCancel={() => undefined}
    >
      <input aria-label="Password" />
    </ConfirmDialog>
  );
}

describe('ConfirmDialog', () => {
  afterEach(cleanup);

  // Verifies: NFR-APP-002 (A2: Cancel is focused first; Enter in a field confirms)
  it('focuses Cancel first and confirms on Enter when nothing blocks it', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup({ delay: null });
    render(<Host onConfirm={onConfirm} />);
    expect(await screen.findByRole('button', { name: 'Cancel' })).toHaveFocus();
    await user.click(screen.getByLabelText('Password'));
    await user.keyboard('{Enter}');
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Delete it' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-003 (P6: the submit is replaced by the inline alert)
  it('replaces the confirm button with an alert and ignores Enter while blocked', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup({ delay: null });
    render(<Host onConfirm={onConfirm} blockedAlert={{ title: 'Not allowed.', body: 'Ask.' }} />);
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).queryByRole('button', { name: 'Delete it' })).toBeNull();
    expect(within(dialog).getByRole('alert')).toHaveTextContent('Not allowed.');
    await user.click(within(dialog).getByLabelText('Password'));
    await user.keyboard('{Enter}');
    expect(onConfirm).not.toHaveBeenCalled();
  });

  // speaker-room.html f3 and speaker-groups.html f8: a state-based refusal keeps the confirm button, disabled.
  it('keeps a disabled confirm button and ignores Enter with isConfirmDisabled', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup({ delay: null });
    render(
      <ConfirmDialog
        isOpen
        title="Delete?"
        description="x"
        confirmLabel="Delete it"
        isConfirmDisabled
        onConfirm={onConfirm}
        onCancel={() => undefined}
      >
        <input aria-label="Password" />
      </ConfirmDialog>,
    );
    expect(await screen.findByRole('button', { name: 'Delete it' })).toBeDisabled();
    await user.click(screen.getByLabelText('Password'));
    await user.keyboard('{Enter}');
    expect(onConfirm).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-003 (N6: focus on the removed confirm button moves to Close)
  it('moves focus from the confirm button to Close when it becomes blocked', async () => {
    function Toggle() {
      const [blocked, setBlocked] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setBlocked(true)}>
            Block
          </button>
          <Host onConfirm={() => undefined} blockedAlert={blocked ? { title: 'No.' } : null} />
        </>
      );
    }
    render(<Toggle />);
    const confirm = await screen.findByRole('button', { name: 'Delete it' });
    confirm.focus();
    expect(confirm).toHaveFocus();
    // The Block button sits outside the modal (inert); trigger the change by its handler.
    (screen.getByText('Block', { selector: 'button', ignore: '' }) as HTMLButtonElement).click();
    // The X goes too: one "Close" is left.
    await waitFor(() => expect(confirm).not.toBeInTheDocument());
    expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus();
  });

  // Verifies: FR-APP-003 (N6: focus the user placed elsewhere is not taken)
  it('does not take focus when the confirm button did not have it', async () => {
    function Toggle() {
      const [blocked, setBlocked] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setBlocked(true)}>
            Block
          </button>
          <Host onConfirm={() => undefined} blockedAlert={blocked ? { title: 'No.' } : null} />
        </>
      );
    }
    render(<Toggle />);
    const field = await screen.findByLabelText('Password');
    field.focus();
    (screen.getByText('Block', { selector: 'button', ignore: '' }) as HTMLButtonElement).click();
    await screen.findByRole('alert');
    expect(field).toHaveFocus();
  });
});
