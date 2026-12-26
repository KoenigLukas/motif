import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ConfirmDialog, OneTimeSecret, PasswordField } from './index';

describe('Account components', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  // Verifies: FR-APP-007, NFR-APP-002 (alertdialog, Cancel focused first, labelled by title)
  it('ConfirmDialog is an alertdialog with Cancel focused first and a destructive confirm', async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    render(
      <ConfirmDialog
        isOpen
        title="Delete your account?"
        description="This permanently deletes your account."
        confirmLabel="Delete my account"
        onConfirm={onConfirm}
        onCancel={onCancel}
      />,
    );

    const dialog = await screen.findByRole('alertdialog', { name: 'Delete your account?' });
    expect(dialog).toHaveAccessibleDescription('This permanently deletes your account.');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();

    await user.tab();
    expect(within(dialog).getByRole('button', { name: 'Delete my account' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onCancel).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-007 (A1 Escape cancels)
  it('ConfirmDialog cancels with the Cancel button and with Escape', async () => {
    const user = userEvent.setup();
    const onCancel = vi.fn();
    render(
      <ConfirmDialog
        isOpen
        title="Revoke invitation?"
        description="The link stops working."
        confirmLabel="Revoke"
        onConfirm={() => undefined}
        onCancel={onCancel}
      />,
    );
    await screen.findByRole('alertdialog');
    await user.keyboard('{Escape}');
    expect(onCancel).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onCancel).toHaveBeenCalledTimes(2);
  });

  // Verifies: FR-APP-006, FR-APP-007 (loading state; the server decides, nothing optimistic)
  it('ConfirmDialog shows the loading state and ignores Cancel and Escape while confirming', async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    render(
      <ConfirmDialog
        isOpen
        isConfirming
        title="Delete user?"
        description="Gone for good."
        confirmLabel="Delete user"
        onConfirm={onConfirm}
        onCancel={onCancel}
      />,
    );
    const dialog = await screen.findByRole('alertdialog');
    const confirm = within(dialog).getByRole('button', { name: /Delete user/ });
    expect(confirm).toHaveAttribute('data-pending', 'true');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled();
    await user.keyboard('{Escape}');
    await user.click(confirm);
    expect(onCancel).not.toHaveBeenCalled();
    expect(onConfirm).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-007, NFR-APP-002 (A14 inline error, extra content, Enter confirms)
  it('ConfirmDialog shows an inline error and extra content such as a password field', async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog
        isOpen
        title="Delete your account?"
        description="This permanently deletes your account."
        confirmLabel="Delete my account"
        error={{ message: 'Enter your current password again.', details: 'Code: wrong_password' }}
        onConfirm={onConfirm}
        onCancel={() => undefined}
      >
        <PasswordField
          label="Current password"
          toggleLabel="Show current password"
          autoComplete="current-password"
        />
      </ConfirmDialog>,
    );

    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByRole('alert')).toHaveTextContent('1 problem needs attention.');
    expect(within(dialog).getByRole('alert')).toHaveTextContent('Enter your current password again.');
    expect(within(dialog).getByRole('alert')).toHaveTextContent('Code: wrong_password');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();

    await user.click(within(dialog).getByLabelText('Current password'));
    await user.keyboard('secret{Enter}');
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-012, NFR-APP-002 (S5: announce "Copied", never the value; A14 status exists first)
  it('OneTimeSecret copies and announces only "Copied" through role=status', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const setItem = vi.spyOn(Storage.prototype, 'setItem');

    render(
      <OneTimeSecret
        label="Reset code"
        value="K7MP-4W9X-2QRN-8VBT"
        warning="Write this reset code down now."
      />,
    );
    const status = screen.getByRole('status');
    expect(status).toBeEmptyDOMElement();
    expect(screen.getByRole('group', { name: 'Reset code' })).toBeInTheDocument();
    expect(screen.getByText('K7MP-4W9X-2QRN-8VBT')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Copy reset code' }));
    expect(writeText).toHaveBeenCalledWith('K7MP-4W9X-2QRN-8VBT');
    expect(await screen.findByText('Copied')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(/^Copied$/);
    expect(screen.getByRole('status')).not.toHaveTextContent('K7MP');
    expect(setItem).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-012 (clipboard-unavailable fallback)
  it('OneTimeSecret falls back to a select-the-text instruction when the clipboard fails', async () => {
    const user = userEvent.setup();
    vi.stubGlobal('navigator', {
      ...navigator,
      clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
    });

    render(<OneTimeSecret label="Invitation link" value="https://x.example/signup#token=abc" kind="link" />);
    await user.click(screen.getByRole('button', { name: 'Copy invitation link' }));
    expect(await screen.findByText(/Select the link and copy it yourself/)).toBeInTheDocument();
    expect(screen.queryByText(/Select the code/)).toBeNull();
    expect(screen.queryByText('Copied')).toBeNull();
    expect(screen.getByText('https://x.example/signup#token=abc')).toBeInTheDocument();
  });
});
