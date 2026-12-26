import { createRef } from 'react';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NewPasswordFields, type NewPasswordFieldsProps } from './NewPasswordFields';

function props(over: Partial<NewPasswordFieldsProps> = {}): NewPasswordFieldsProps {
  return {
    kind: 'signup',
    passwordRef: createRef<HTMLInputElement>(),
    confirmRef: createRef<HTMLInputElement>(),
    password: '',
    confirm: '',
    onPasswordChange: vi.fn(),
    onConfirmChange: vi.fn(),
    onPasswordBlur: vi.fn(),
    onConfirmBlur: vi.fn(),
    ...over,
  };
}

describe('NewPasswordFields (FEAT-072, FR-APP-010)', () => {
  afterEach(cleanup);

  it('labels the pair for signup and wires the refs', () => {
    const p = props();
    render(<NewPasswordFields {...p} />);
    const password = screen.getByLabelText(/^Password \(required\)/);
    expect(password).toHaveAttribute('name', 'password');
    expect(password).toHaveAttribute('autocomplete', 'new-password');
    expect(p.passwordRef.current).toBe(password);
    expect(p.confirmRef.current).toBe(screen.getByLabelText(/^Confirm password/));
  });

  it('labels the pair for recovery', () => {
    render(<NewPasswordFields {...props({ kind: 'recovery' })} />);
    expect(screen.getByLabelText(/^New password \(required\)/)).toHaveAttribute('name', 'newPassword');
    expect(screen.getByLabelText(/^Confirm new password/)).toHaveAttribute('name', 'confirmPassword');
  });

  it('reports changes and blurs', () => {
    const p = props();
    render(<NewPasswordFields {...p} />);
    fireEvent.change(screen.getByLabelText(/^Password \(required\)/), { target: { value: 'abc' } });
    fireEvent.change(screen.getByLabelText(/^Confirm password/), { target: { value: 'abd' } });
    fireEvent.blur(screen.getByLabelText(/^Password \(required\)/));
    fireEvent.blur(screen.getByLabelText(/^Confirm password/));
    expect(p.onPasswordChange).toHaveBeenCalledWith('abc');
    expect(p.onConfirmChange).toHaveBeenCalledWith('abd');
    expect(p.onPasswordBlur).toHaveBeenCalled();
    expect(p.onConfirmBlur).toHaveBeenCalled();
  });

  it('shows the rules and counts code points, not UTF-16 units, for the length rule', () => {
    // Eight emoji are 16 UTF-16 units but 8 code points; seven are 7 code points.
    const { rerender } = render(<NewPasswordFields {...props({ password: '😀'.repeat(7) })} />);
    expect(screen.getAllByText(/At least 8 characters/).length).toBeGreaterThan(0);
    expect(screen.getByLabelText(/^Password \(required\)/)).toHaveValue('😀'.repeat(7));
    rerender(<NewPasswordFields {...props({ password: '😀'.repeat(8) })} />);
    expect(screen.getByLabelText(/^Password \(required\)/)).toHaveValue('😀'.repeat(8));
  });

  it('describes a field by its error', () => {
    render(<NewPasswordFields {...props({ passwordError: 'Too short', confirmError: 'No match' })} />);
    expect(screen.getByLabelText(/^Password \(required\)/)).toHaveAccessibleDescription(/Too short/);
    expect(screen.getByLabelText(/^Confirm password/)).toHaveAccessibleDescription(/No match/);
    expect(screen.getByLabelText(/^Password \(required\)/)).toHaveAttribute('aria-invalid', 'true');
  });
});
