import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { SoundWave } from './SoundWave';

function bars(seed: string, state?: 'moving' | 'still' | 'flat') {
  const { container, unmount } = render(<SoundWave seed={seed} state={state} />);
  const wave = container.firstElementChild!;
  const read = {
    hidden: wave.getAttribute('aria-hidden'),
    state: wave.getAttribute('data-sound-wave'),
    heights: [...wave.querySelectorAll('pattern rect')].map((rect) => rect.getAttribute('height')),
  };
  unmount();
  return read;
}

describe('SoundWave (ADR 0119)', () => {
  // Verifies: FR-APP-016, NFR-APP-002 (decorative; the wave belongs to its session)
  it('draws the same wave for one session, another for the next, and hides it from assistive technology', () => {
    const first = bars('session-a');
    expect(first.hidden).toBe('true');
    expect(first.state).toBe('moving');
    expect(bars('session-a').heights).toEqual(first.heights);
    expect(bars('session-b').heights).not.toEqual(first.heights);
  });

  // Verifies: FR-PLAY-007 (never a picture of sound before a source sounds)
  it('is a dotted line while nothing sounds yet', () => {
    expect(new Set(bars('session-a', 'flat').heights)).toEqual(new Set(['3']));
    expect(bars('session-a', 'still').heights).toEqual(bars('session-a').heights);
  });
});
