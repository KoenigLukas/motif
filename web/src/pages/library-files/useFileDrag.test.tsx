import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { useFileDrag } from './useFileDrag';

afterEach(cleanup);

/** jsdom has no DragEvent with a `dataTransfer`. */
function drag(type: string, types: readonly string[] = ['Files']): Event {
  const event = Object.assign(new Event(type, { bubbles: true, cancelable: true }), { dataTransfer: { types, dropEffect: 'copy' }, relatedTarget: null });
  act(() => void document.body.dispatchEvent(event));
  return event;
}

describe('useFileDrag', () => {
  // Verifies: FR-AUDIO-018
  it('LF-6 opens the drop zone for files from the computer only, and keeps a drop beside it from leaving the page', () => {
    const { result, rerender } = renderHook(({ isEnabled }) => useFileDrag(isEnabled), { initialProps: { isEnabled: true } });
    drag('dragenter', ['text/plain']);
    expect(result.current).toBe(false);
    drag('dragenter');
    expect(result.current).toBe(true);
    expect(drag('dragover').defaultPrevented).toBe(true);
    drag('dragleave');
    expect(result.current).toBe(false);
    drag('dragenter');
    drag('drop');
    expect(result.current).toBe(false);
    rerender({ isEnabled: false });
    drag('dragenter');
    expect(result.current).toBe(false);
  });
});
