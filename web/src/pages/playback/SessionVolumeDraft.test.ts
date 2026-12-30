import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useVolumeDraft } from './SessionVolumeDraft';

/** A slider whose sends wait until the test answers them: a taken value becomes the confirmed one. */
function renderDraft() {
  const sent: number[] = [];
  const answers: ((isTaken: boolean) => void)[] = [];
  const view = renderHook(
    ({ confirmed }) =>
      useVolumeDraft(confirmed, async (value) => {
        sent.push(value);
        if (await new Promise<boolean>((resolve) => answers.push(resolve))) {
          view.rerender({ confirmed: value });
        }
      }),
    { initialProps: { confirmed: 40 } },
  );
  return {
    sent,
    shown: () => view.result.current.value,
    moveTo: (value: number) => act(() => view.result.current.onChange(value)),
    abandon: () => act(() => view.result.current.abandon()),
    letGoAt: (value: number) => act(() => view.result.current.onChangeEnd(value)),
    answer: (index: number, isTaken: boolean) => act(async () => answers[index]!(isTaken)),
  };
}

describe('useVolumeDraft', () => {
  // Verifies: FR-APP-006, FR-AUDIO-010 (D-263: the wish shows before the answer, and the last of several wins)
  it('shows the released level at once and sends only the newest of those chosen meanwhile', async () => {
    const { sent, shown, letGoAt, answer } = renderDraft();
    letGoAt(50);
    expect(shown()).toBe(50);
    letGoAt(60);
    letGoAt(70);
    expect(shown()).toBe(70);
    expect(sent).toEqual([50]);
    await answer(0, true);
    expect(shown()).toBe(70);
    expect(sent).toEqual([50, 70]);
    await answer(1, false);
    expect(shown()).toBe(50);
  });

  // Verifies: FR-APP-006, FR-AUDIO-010 (a refused level takes no later one with it)
  it('still sends the second level when the first one is refused', async () => {
    const { sent, shown, letGoAt, answer } = renderDraft();
    letGoAt(50);
    letGoAt(60);
    await answer(0, false);
    expect(shown()).toBe(60);
    expect(sent).toEqual([50, 60]);
    await answer(1, true);
    expect(shown()).toBe(60);
  });

  // Verifies: FR-APP-006, FR-AUDIO-010 (BUG-150: a handle taken again stays under the finger)
  it('leaves a handle that is held again where it is when the answer of the release before comes', async () => {
    const { sent, shown, moveTo, letGoAt, answer } = renderDraft();
    letGoAt(50);
    moveTo(64);
    await answer(0, true);
    expect(shown()).toBe(64);
    letGoAt(65);
    expect(sent).toEqual([50, 65]);
    await answer(1, true);
    expect(shown()).toBe(65);
  });

  // Verifies: FR-APP-006, FR-AUDIO-010 (BUG-150: the value that waited is not the one under the finger)
  it('keeps the held value while two releases before it are still being sent', async () => {
    const { sent, shown, moveTo, letGoAt, answer } = renderDraft();
    letGoAt(50);
    letGoAt(60);
    moveTo(71);
    await answer(0, true);
    await answer(1, false);
    expect(sent).toEqual([50, 60]);
    expect(shown()).toBe(71);
  });

  // Verifies: FR-APP-006, FR-AUDIO-010 (BUG-150: a drag that ends with its slider leaves nothing behind)
  it('forgets a drag whose slider went away while the release before it is still being sent', async () => {
    const { sent, shown, moveTo, abandon, letGoAt, answer } = renderDraft();
    letGoAt(50);
    moveTo(64);
    abandon();
    expect(shown()).toBe(50);
    await answer(0, false);
    expect(shown()).toBe(40);
    moveTo(70);
    abandon();
    expect(shown()).toBe(40);
    expect(sent).toEqual([50]);
  });
});
