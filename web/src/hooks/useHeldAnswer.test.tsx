import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { normalizeNetworkError } from '../errors';
import { createHeldAnswers } from '../session/heldAnswers';
import { useHeldAnswer } from './useHeldAnswer';

const LOST = normalizeNetworkError();
const REFUSED = { ...LOST, kind: 'api', code: 'forbidden' } as unknown as typeof LOST;

describe('useHeldAnswer', () => {
  // Verifies: FR-APP-006 (a refusal takes away what was held, and leaves what the open page read itself)
  it('lets a refusal win over a held answer only', () => {
    const list = createHeldAnswers().list<string>('rooms');
    list.put('of before');
    const { result } = renderHook(() => useHeldAnswer(list));
    expect(result.current().keepsAfter(LOST)).toBe(true);
    expect(list.get()).toBe('of before');
    expect(result.current().keepsAfter(REFUSED)).toBe(false);
    expect(list.get()).toBeUndefined();

    expect(result.current().accept('of now')).toBe('of now');
    expect(result.current().keepsAfter(REFUSED)).toBe(true);
    expect(list.get()).toBeUndefined();
  });

  // Verifies: FR-APP-006 (the next folder in the same page begins without an answer of its own)
  it('begins anew with another subject', () => {
    const list = createHeldAnswers().list<string>('rooms');
    const { result, rerender } = renderHook(({ subject }) => useHeldAnswer(list, subject), { initialProps: { subject: 'a' } });
    result.current().accept('of a');
    rerender({ subject: 'b' });
    expect(result.current().keepsAfter(REFUSED)).toBe(false);
  });

  // Verifies: FR-AUTH-013 (an answer that was on its way at sign-out reaches nobody)
  it('gives an answer to the user who asked', () => {
    const [before, after] = [createHeldAnswers().list<string>('rooms'), createHeldAnswers().list<string>('rooms')];
    const { result, rerender } = renderHook(({ held }) => useHeldAnswer(held), { initialProps: { held: before } });
    const turn = result.current();
    rerender({ held: after });
    turn.accept('of the first user');
    expect(after.get()).toBeUndefined();
    expect(before.get()).toBe('of the first user');
  });
});
