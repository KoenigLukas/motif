import { act, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../../../api';
import { KITCHEN_PLAYBACK_SESSION } from '../../../mock/scenarios';
import { placeHue } from '../../../theme/light/placeColour';
import { PlaybackCover, PlaybackLevelMark } from './PlaybackBarSong';

const playback = (sourceStatus: PlaybackSession['sourceStatus'], coverId?: string): PlaybackSession => ({
  ...KITCHEN_PLAYBACK_SESSION,
  lifecycle: 'active',
  sourceStatus,
  bluetoothTrack: { title: 'Harbour', ...(coverId ? { coverId } : {}) },
});

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('PlaybackLevelMark', () => {
  // Verifies: FR-APP-016, FR-PLAY-007
  it.each([
    { name: 'moves beside a cover', session: playback('connected', 'c1'), besideHills: true, mark: 'moving' },
    { name: 'rests beside a cover while paused', session: playback('paused', 'c2'), besideHills: true, mark: 'resting' },
    { name: 'is left out beside hills', session: playback('connected'), besideHills: true, mark: 'none' },
    { name: 'is left out beside resting hills', session: playback('paused'), besideHills: true, mark: 'none' },
    { name: 'shows without a cover beside a drawn speaker', session: playback('connected'), besideHills: false, mark: 'moving' },
    { name: 'is no picture of sound while a phone is awaited', session: playback('waiting', 'c3'), besideHills: false, mark: 'none' },
  ])('$name', ({ session, besideHills, mark }) => {
    const { container } = render(<PlaybackLevelMark session={session} besideHills={besideHills} />);
    const bars = container.querySelector('[data-icon="playing"]');
    expect(bars === null ? 'none' : bars.hasAttribute('data-active') ? 'moving' : 'resting').toBe(mark);
  });
});

describe('PlaybackLevelMark beside PlaybackCover', () => {
  // Verifies: FR-APP-016
  it('keeps a sign that music plays when the colour of the cover cannot be read', async () => {
    const session = playback('connected', 'c5');
    const { container } = render(
      <>
        <PlaybackCover session={session} />
        <PlaybackLevelMark session={session} />
      </>,
    );
    // The colour is read from an image of its own, which fails here; the picture itself still stands.
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(container.querySelector('img')).not.toBeNull();
    expect(container.querySelector('[data-icon="playing"]')).toHaveAttribute('data-active');
  });
});

describe('PlaybackCover', () => {
  // Verifies: FR-APP-016, FR-AUDIO-023
  it('shows the hills of the place in its colour once the cover cannot be read, moving while it sounds', () => {
    const { container, rerender } = render(<PlaybackCover session={playback('connected', 'c4')} />);
    expect(container.querySelector('[data-place-hills]')).toBeNull();
    fireEvent.error(container.querySelector('img')!);
    const hills = container.querySelector('[data-place-hills]')!;
    expect(hills).toHaveAttribute('data-active');
    expect((container.firstElementChild as HTMLElement).style.getPropertyValue('--motif-hue')).toBe(
      String(placeHue(KITCHEN_PLAYBACK_SESSION.origin.id, [])),
    );
    rerender(<PlaybackCover session={playback('paused', 'c4')} />);
    expect(hills).not.toHaveAttribute('data-active');
  });
});
