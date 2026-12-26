import { act, cleanup, render, screen } from '@testing-library/react';
import { useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useBarsHeight } from './useBarsHeight';

let height = 0;
let measure: () => void = () => undefined;

beforeEach(() => {
  height = 100;
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) { measure = callback; }
    observe() { /* the test calls measure */ }
    disconnect() { /* nothing observed */ }
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function Shell({ hasMessage }: { readonly hasMessage: boolean }) {
  const shell = useRef<HTMLDivElement>(null);
  const place = useBarsHeight(shell);
  return (
    <div ref={shell} data-testid="shell">
      <main><button type="button">Save</button></main>
      <div data-messages="" data-empty={hasMessage ? undefined : ''} />
      <div data-testid="place" ref={place} />
    </div>
  );
}

/** A page of 1000 px in a window of 500 px, with a button whose lower edge stands at `button`. */
function show(scrollTop: number, button: number, hasMessage: boolean) {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function rect(this: HTMLElement) {
    const bottom = this.tagName === 'MAIN' ? 500 : button;
    return { height, bottom } as DOMRect;
  });
  render(<Shell hasMessage={hasMessage} />);
  const main = screen.getByRole('main');
  Object.defineProperties(main, { clientHeight: { value: 500 }, scrollHeight: { value: 1000 } });
  main.scrollTop = scrollTop;
  const save = screen.getByRole('button', { name: 'Save' });
  save.scrollIntoView = vi.fn();
  save.focus();
  height = 160;
  act(() => measure());
  return { main, save };
}

describe('the measured place of the bars', () => {
  afterEach(() => vi.restoreAllMocks());

  // Verifies: NFR-APP-002 (a message covers neither the end of the page nor the control just used)
  it.each([
    ['keeps a page at its end when a message comes', { at: 500, button: 400, message: true, top: 1000, scrolls: 0 }],
    ['scrolls the focused control clear of a message', { at: 100, button: 380, message: true, top: 100, scrolls: 1 }],
    ['leaves a control in sight alone', { at: 100, button: 300, message: true, top: 100, scrolls: 0 }],
    ['never moves the page for the player bar', { at: 500, button: 380, message: false, top: 500, scrolls: 0 }],
  ])('%s', (_name, { at, button, message, top, scrolls }) => {
    const { main, save } = show(at, button, message);
    expect(screen.getByTestId('shell').style.getPropertyValue('--motif-shell-bars')).toBe('160px');
    expect(main.scrollTop).toBe(top);
    expect(save.scrollIntoView).toHaveBeenCalledTimes(scrolls);
  });
});
