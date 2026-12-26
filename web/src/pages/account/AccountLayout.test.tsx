import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AccountLayout, AccountSubmit } from './AccountLayout';

describe('the account forms at the door', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  // Verifies: NFR-AUTH-005
  it('counts a pause down on the disabled button, which keeps its name', () => {
    const shared = { label: 'Sign in', pendingLabel: 'Signing in...', isPending: false, pauseId: 'why' };
    const { rerender } = render(<AccountSubmit {...shared} pause={{ isPaused: true, secondsLeft: 65 }} />);
    const button = screen.getByRole('button', { name: 'Sign in' });
    expect(button).toBeDisabled();
    expect(button).toHaveTextContent('1:05');
    expect(button).toHaveAttribute('aria-describedby', 'why');

    rerender(<AccountSubmit {...shared} pause={{ isPaused: false, secondsLeft: 0 }} />);
    expect(button).toBeEnabled();
    expect(button).toHaveTextContent(/^Sign in$/);
  });

  // Verifies: NFR-APP-002
  it('keeps the button and then the field in view when a keyboard opens, not when a browser bar folds', () => {
    const view = Object.assign(new EventTarget(), { height: 844, scale: 1 });
    vi.stubGlobal('visualViewport', view);
    const shrinkTo = (height: number) => {
      view.height = height;
      view.dispatchEvent(new Event('resize'));
    };
    render(
      <AccountLayout title="Sign in">
        <form>
          <input aria-label="Username" />
          <button type="submit">Go</button>
        </form>
      </AccountLayout>,
    );
    const field = screen.getByLabelText('Username');
    field.focus();
    const shown: string[] = [];
    field.scrollIntoView = () => shown.push('field');
    screen.getByRole('button', { name: 'Go' }).scrollIntoView = () => shown.push('button');

    shrinkTo(788);
    expect(shown).toEqual([]);
    shrinkTo(430);
    expect(shown).toEqual(['button', 'field']);
  });
});
