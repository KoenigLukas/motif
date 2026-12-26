import { describe, expect, it, vi } from 'vitest';

/** Resolves true when a frame requested now fires within `ms` real milliseconds. */
function frameFires(ms = 500): Promise<boolean> {
  return new Promise((resolve) => {
    const timer = setTimeout(() => resolve(false), ms);
    window.requestAnimationFrame(() => {
      clearTimeout(timer);
      resolve(true);
    });
  });
}

describe('animation frames after fake timers (BUG-075)', () => {
  // jsdom runs animation frames and its focus fixup on one setInterval, taken from the global object
  // when the first of them is scheduled and dropped once none is pending. Any DOM change while an
  // element has focus schedules the fixup, so a re-render under fake timers puts it on the fake clock; after the switch back to real
  // timers jsdom still holds that interval's handle and never starts a real one, so no frame fires
  // again in the worker (the RP-9 and add-speakers flakes, whose focus moves wait for a frame).
  // src/test/setup.ts keeps a real interval running, so the fixup never needs a new one.
  // Verifies: NFR-APP-002 (the focus moves that wait for a frame still run; BUG-075)
  it('frames still fire after a DOM change with focus under fake timers', async () => {
    const button = document.createElement('button');
    document.body.append(button);
    button.focus();
    expect(button).toHaveFocus();
    // Let jsdom's interval run the focus fixup and stop, as it does between two user steps.
    await new Promise((resolve) => setTimeout(resolve, 100));

    vi.useFakeTimers();
    button.setAttribute('aria-label', 'Changed while focused');
    vi.useRealTimers();
    button.remove();

    expect(await frameFires()).toBe(true);
  });
});
