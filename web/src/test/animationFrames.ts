/**
 * Keeps jsdom's animation frames running for the whole worker (BUG-075).
 *
 * jsdom (31) runs `requestAnimationFrame` callbacks and its focus fixup on one `setInterval`. It
 * starts the interval when the first of them is scheduled and stops it once none is pending, and
 * it takes `setInterval` from the global object at that moment. Any DOM change while an element
 * has focus schedules the fixup, so a re-render under Vitest's fake timers starts the interval on
 * the fake clock. Back on real timers that interval is gone, but jsdom still holds its handle and
 * never starts a real one: no frame fires again in the worker. Test files share their worker
 * (ADR 0102), so one such file broke the focus moves that wait for a frame in later files (in the room
 * plan of that time, add speakers in RoomsPage).
 *
 * A frame that always requests the next one keeps a real interval running, so jsdom never needs a
 * new one. It goes through jsdom's own `requestAnimationFrame`, taken here while real timers are
 * installed, because fake timers replace the global one. Call it once with real timers installed.
 */
export function keepAnimationFramesRunning(): void {
  const state = globalThis as { __motifFramesKept?: boolean };
  if (state.__motifFramesKept || typeof window.requestAnimationFrame !== 'function') {
    return;
  }
  state.__motifFramesKept = true;
  const requestFrame = window.requestAnimationFrame.bind(window);
  const tick = () => {
    requestFrame(tick);
  };
  requestFrame(tick);
}
