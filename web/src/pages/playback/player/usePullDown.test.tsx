import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { touch } from '../../../test/touch';
import { usePullDown } from './usePullDown';

const onPulled = vi.fn();
afterEach(cleanup);

function Surface({ staysAway }: { readonly staysAway: boolean }) {
  const pull = usePullDown({ limit: 110, moves: (touched) => touched.closest<HTMLElement>('[data-surface]'), fades: true, staysAway, onPulled });
  return (
    <div data-surface="" data-testid="surface">
      <button type="button" {...pull.handlers} onClick={() => pull.wasPull() || onPulled('press')}>
        Grip
      </button>
    </div>
  );
}

describe('usePullDown', () => {
  // Verifies: NFR-APP-002
  it.each([false, true])('puts the surface back when a second finger comes down during a pull (stays away: %s)', (staysAway) => {
    onPulled.mockClear();
    render(<Surface staysAway={staysAway} />);
    const [grip, surface] = [screen.getByRole('button'), screen.getByTestId('surface')];
    touch(grip, 'touchStart', { y: 100 });
    touch(grip, 'touchMove', { y: 260 });
    expect(surface.style.translate).toBe('0px 160px');
    touch(grip, 'touchStart', { y: 260 }, { x: 200, y: 100 });
    expect(surface.style.translate).toBe('');
    expect(surface.style.opacity).toBe('');
    expect(surface).not.toHaveAttribute('data-pulled');
    touch(grip, 'touchEnd', { y: 260 });
    touch(grip, 'touchEnd');
    // The press that ends this touch is none.
    fireEvent.click(grip);
    expect(onPulled).not.toHaveBeenCalled();

    // One finger pulls as before.
    touch(grip, 'touchStart', { y: 100 });
    touch(grip, 'touchMove', { y: 260 });
    touch(grip, 'touchEnd');
    expect(onPulled).toHaveBeenCalledTimes(1);
  });
});
