
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  FormAlert,
  PasswordField,
  Switch,
  TextField,
} from './index';

describe('Form components', () => {
  afterEach(() => {
    cleanup();
  });

  // Verifies: NFR-APP-002 (A10 visible label, help and error linked by aria-describedby)
  it('TextField has a visible label, help text and a linked field error', () => {
    render(
      <TextField
        label="Username"
        isRequired
        help="3 to 32 letters, digits, dots, dashes or underscores."
        error="That username is already taken."
        autoComplete="username"
      />,
    );

    const input = screen.getByLabelText(/Username/);
    expect(input).toHaveAttribute('autocomplete', 'username');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText('(required)')).toBeInTheDocument();
    const describedBy = input.getAttribute('aria-describedby') ?? '';
    const texts = describedBy
      .split(' ')
      .map((id) => document.getElementById(id)?.textContent ?? '');
    expect(texts.join('|')).toContain('3 to 32 letters');
    expect(texts.join('|')).toContain('That username is already taken.');
    expect(document.querySelector('[data-icon="alert-error"]')).not.toBeNull();
  });

  // Verifies: FR-APP-005, NFR-APP-002 (CD1.6: fixed label, only aria-pressed changes; A1 keyboard)
  it('PasswordField toggle keeps a fixed label and changes only aria-pressed', async () => {
    const user = userEvent.setup();
    render(<PasswordField label="Password" autoComplete="current-password" />);

    const input = screen.getByLabelText('Password');
    expect(input).toHaveAttribute('type', 'password');
    expect(input).toHaveAttribute('autocomplete', 'current-password');
    const toggle = screen.getByRole('button', { name: 'Show password' });
    expect(toggle).toHaveAttribute('aria-pressed', 'false');

    await user.tab();
    await user.tab();
    expect(toggle).toHaveFocus();
    await user.keyboard('{Enter}');

    const after = screen.getByRole('button', { name: 'Show password' });
    expect(after).toHaveAttribute('aria-pressed', 'true');
    expect(input).toHaveAttribute('type', 'text');
    expect(screen.queryByRole('button', { name: 'Hide password' })).toBeNull();
  });

  // Verifies: FR-APP-005 (mismatch is an inline error before anything is sent)
  it('PasswordField shows a mismatch error before sending, after the field was left', async () => {
    const user = userEvent.setup();

    function Repeat() {
      return <PasswordField label="Confirm password" mustMatch="abcdefgh" />;
    }

    render(
      <>
        <Repeat />
        <button type="button">Elsewhere</button>
      </>,
    );
    const input = screen.getByLabelText('Confirm password');
    await user.type(input, 'abcdefg');
    expect(screen.queryByText('The passwords do not match.')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Elsewhere' }));
    expect(screen.getByText('The passwords do not match.')).toBeInTheDocument();
    expect(input).toHaveAttribute('aria-invalid', 'true');

    await user.click(input);
    await user.type(input, 'h');
    expect(screen.queryByText('The passwords do not match.')).toBeNull();
  });

  // Verifies: FR-APP-005 (A14, A15: count only, never the field messages)
  it('FormAlert only counts the problems and is focusable for A15', () => {
    const { rerender } = render(<FormAlert count={2} />);
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('2 problems need attention.');
    expect(alert.parentElement).toHaveAttribute('tabindex', '-1');

    rerender(<FormAlert count={1} body="Choose another username." details="Code: username_taken" />);
    expect(screen.getByRole('alert')).toHaveTextContent('1 problem needs attention.');
    expect(screen.getByRole('alert')).toHaveTextContent('Choose another username.');
    const details = screen.getByRole('alert').querySelector('details');
    expect(details).not.toBeNull();
    expect(details).not.toHaveAttribute('open');
    expect(details).toHaveTextContent('Code: username_taken');

    rerender(<FormAlert count={0} />);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  // Verifies: FR-APP-006 (A1 keyboard, A9 label, A18 target hit area)
  it('Switch has a label, description, no On/Off word and toggles with Space', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <Switch label="Administrator" description="Can manage users." onChange={onChange} />,
    );

    const toggle = screen.getByRole('switch', { name: 'Administrator' });
    expect(toggle).not.toBeChecked();
    expect(toggle).toHaveAccessibleDescription('Can manage users.');
    // The knob shows the state; the role says it (ADR 0119: show it or say it, never both).
    expect(screen.queryByText('Off')).toBeNull();

    await user.tab();
    expect(toggle).toHaveFocus();
    await user.keyboard(' ');
    expect(onChange).toHaveBeenCalledWith(true);
    expect(toggle).toBeChecked();
    expect(screen.queryByText('On')).toBeNull();
  });
});
