import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CHECKS_SAID_AFTER_MS, PasswordChecks } from './PasswordChecks';

describe('PasswordChecks', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies: FR-APP-010
  // Verifies: FR-AUTH-010
  // Verifies: NFR-APP-002
  it('ticks each rule off in text and symbol, and speaks once when the rules have settled', () => {
    const { rerender } = render(<PasswordChecks id="rules" value="" />);
    const items = () => Array.from(screen.getByRole('group', { name: 'Password rules' }).children);
    const said = screen.getByTestId('password-checks-said');
    expect(items().map((item) => item.textContent)).toEqual([
      'At least 8 characters: not checked yet',
      'No spaces: not checked yet',
    ]);
    const description = document.getElementById('rules')?.textContent;

    for (const value of ['s', 'su', 'sun flower']) {
      rerender(<PasswordChecks id="rules" value={value} />);
    }
    expect(items().map((item) => item.textContent)).toEqual(['At least 8 characters: met', 'No spaces: not met']);
    expect(items().map((item) => item.querySelector('svg') !== null)).toEqual([true, false]);
    // Nothing was said while typing, and the description of the field did not change under it.
    expect(said).toBeEmptyDOMElement();
    expect(document.getElementById('rules')?.textContent).toBe(description);

    act(() => vi.advanceTimersByTime(CHECKS_SAID_AFTER_MS));
    expect(said).toHaveTextContent('Still missing: No spaces.');

    rerender(<PasswordChecks id="rules" value="sunflower" />);
    act(() => vi.advanceTimersByTime(CHECKS_SAID_AFTER_MS));
    expect(said).toHaveTextContent('The password meets every rule.');
  });
});
