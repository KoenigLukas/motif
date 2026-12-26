import { fireEvent } from '@testing-library/react';
import { expect } from 'vitest';

/** Presses a slider at `percent` of its track and keeps the press; the answer lets go. */
export function dragSlider(slider: HTMLElement, percent: number): () => void {
  const track = slider.closest<HTMLElement>('[data-slider-track]')!;
  track.getBoundingClientRect = () => new DOMRect(0, 0, 100, 10);
  fireEvent.pointerDown(track, { button: 0, pointerId: 1, clientX: percent });
  expect(slider).toHaveValue(String(percent));
  return () => void fireEvent.pointerUp(window, { button: 0, pointerId: 1, clientX: percent });
}
