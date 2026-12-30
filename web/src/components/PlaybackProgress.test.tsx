import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { formatClock, PlaybackProgress, SEEK_COMMIT_DELAY_MS, usePlaybackPosition } from './PlaybackProgress';

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  cleanup();
});

describe('PlaybackProgress', () => {
  // Verifies: FR-APP-016, NFR-APP-002
  it('is a read-only progressbar with a name, a value text and both times', () => {
    render(<PlaybackProgress positionMs={83_000} durationMs={245_000} fileName="So What.flac" />);
    const bar = screen.getByRole('progressbar', { name: 'Progress of So What.flac' });
    expect(bar).toHaveAttribute('aria-valuetext', '1:23 of 4:05');
    expect(bar).not.toHaveAttribute('tabindex');
    expect(bar).not.toHaveAttribute('aria-live');
    expect(bar).toHaveTextContent('1:23');
    expect(bar).toHaveTextContent('4:05');
  });

  it('formats clocks with hours and clamps bad input', () => {
    expect(formatClock(3_723_000)).toBe('1:02:03');
    expect(formatClock(-5)).toBe('0:00');
    expect(formatClock(Number.NaN)).toBe('0:00');
  });
});

describe('usePlaybackPosition', () => {
  // Verifies: FR-APP-016
  it('advances once a second while playing and clamps to the duration', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => usePlaybackPosition({ positionMs: 1000, durationMs: 4000, playing: true }));
    expect(result.current).toBe(1000);
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(result.current).toBe(3000);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(result.current).toBe(4000);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('runs no timer while paused', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => usePlaybackPosition({ positionMs: 1000, durationMs: 4000, playing: false }));
    expect(vi.getTimerCount()).toBe(0);
    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(result.current).toBe(1000);
  });

  it('re-aligns when the position, the duration or the key changes', () => {
    vi.useFakeTimers();
    const { result, rerender } = renderHook(
      (p: { positionMs: number; durationMs: number; key: string }) => usePlaybackPosition({ ...p, playing: true }),
      { initialProps: { positionMs: 0, durationMs: 60_000, key: 'a' } },
    );
    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(result.current).toBe(3000);
    rerender({ positionMs: 10_000, durationMs: 60_000, key: 'a' });
    expect(result.current).toBe(10_000);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(11_000);
    rerender({ positionMs: 10_000, durationMs: 60_000, key: 'b' });
    expect(result.current).toBe(10_000);
    rerender({ positionMs: 10_000, durationMs: 30_000, key: 'b' });
    expect(result.current).toBe(10_000);
  });

  // Verifies: FR-APP-016 (a background tab throttles timers; the position follows the clock)
  it('follows the clock, not the ticks, and redraws when the tab is visible again', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => usePlaybackPosition({ positionMs: 0, durationMs: 900_000, playing: true }));
    vi.setSystemTime(Date.now() + 600_000);
    expect(result.current).toBe(0);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(result.current).toBe(600_000);
    vi.setSystemTime(Date.now() + 30_000);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(631_000);
  });

  // Verifies: FR-APP-016 (BUG-182: a clock drawn a minute after the report begins with that minute, once)
  it('begins with the time since the report came, and counts it only once', () => {
    vi.useFakeTimers();
    const receivedAt = Date.now() - 60_000;
    const { result, rerender } = renderHook(
      (p: { positionMs: number; playing: boolean; receivedAt?: number }) => usePlaybackPosition({ durationMs: 200_000, ...p }),
      { initialProps: { positionMs: 3_000, playing: true, receivedAt } },
    );
    expect(result.current).toBe(63_000);
    rerender({ positionMs: 3_000, playing: false, receivedAt });
    rerender({ positionMs: 3_000, playing: true, receivedAt });
    expect(result.current).toBe(63_000);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(64_000);
    // Another report, also an older one of another playback, is taken with its own age.
    rerender({ positionMs: 5_000, playing: true, receivedAt: Date.now() - 10_000 });
    expect(result.current).toBe(15_000);
    // A paused song waits where it was, and one past its end stays at the end.
    rerender({ positionMs: 7_000, playing: false, receivedAt });
    expect(result.current).toBe(7_000);
    rerender({ positionMs: 190_000, playing: true, receivedAt });
    expect(result.current).toBe(200_000);
  });

  it('keeps the value reached when paused, goes on from there, and ignores a clock set back', () => {
    vi.useFakeTimers();
    const { result, rerender } = renderHook(
      (p: { playing: boolean }) => usePlaybackPosition({ positionMs: 0, durationMs: 900_000, ...p }),
      { initialProps: { playing: true } },
    );
    act(() => {
      vi.advanceTimersByTime(2500);
    });
    rerender({ playing: false });
    expect(result.current).toBe(2500);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(result.current).toBe(2500);
    rerender({ playing: true });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(3500);
    vi.setSystemTime(Date.now() - 3_600_000);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBeGreaterThanOrEqual(3500);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBeGreaterThanOrEqual(4500);
    expect(result.current).toBeLessThanOrEqual(5500);
  });
});

describe('PlaybackProgress stage and file change', () => {
  const fillOf = (c: HTMLElement) => c.querySelector('[class*="fill"]') as HTMLElement;

  // Verifies: FR-AUDIO-022
  it('draws the fill without a transition when the trackKey changes or the position jumps back', () => {
    const { container, rerender } = render(
      <PlaybackProgress positionMs={50_000} durationMs={60_000} fileName="a" trackKey="a" />,
    );
    rerender(<PlaybackProgress positionMs={51_000} durationMs={60_000} fileName="a" trackKey="a" />);
    expect(fillOf(container).className).not.toMatch(/instant/);
    rerender(<PlaybackProgress positionMs={0} durationMs={60_000} fileName="b" trackKey="b" />);
    expect(fillOf(container).className).toMatch(/instant/);
    rerender(<PlaybackProgress positionMs={1_000} durationMs={60_000} fileName="b" trackKey="b" />);
    expect(fillOf(container).className).not.toMatch(/instant/);
    rerender(<PlaybackProgress positionMs={500} durationMs={60_000} fileName="b" trackKey="b" />);
    expect(fillOf(container).className).toMatch(/instant/);
  });
});

describe('PlaybackProgress as a seek slider (FEAT-119, D-231)', () => {
  const DURATION = 245_000;
  const slider = () => screen.getByRole('slider', { name: 'Position in So What.flac' });
  const valueText = () => slider().getAttribute('aria-valuetext');
  const renderSlider = (onSeek: (ms: number) => Promise<unknown> | void) =>
    render(
      <PlaybackProgress positionMs={83_000} durationMs={DURATION} fileName="So What.flac" trackKey="a" onSeek={onSeek} />,
    );
  /** The track is 200 px wide from x = 0, so x = 100 is the middle of the file. */
  const layTrack = () =>
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      left: 0,
      top: 0,
      right: 200,
      bottom: 6,
      width: 200,
      height: 6,
      toJSON: () => ({}),
    });
  const hitArea = () => slider().querySelector('[class*="hit"]') as HTMLElement;

  // Verifies: FR-APP-016, NFR-APP-002
  it('is a focusable slider named after the file, in whole seconds with a clock value text', () => {
    renderSlider(() => undefined);
    const element = slider();
    expect(element).toHaveAttribute('tabindex', '0');
    expect(element).toHaveAttribute('aria-valuemin', '0');
    expect(element).toHaveAttribute('aria-valuemax', '245');
    expect(element).toHaveAttribute('aria-valuenow', '83');
    expect(element).toHaveAttribute('aria-valuetext', '1:23 of 4:05');
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-016, FR-AUDIO-017
  it('steps 10 s on the arrows and 60 s on Page Up and Down, clamped to 0 and the last second', () => {
    vi.useFakeTimers();
    renderSlider(() => undefined);
    const steps: Array<[string, string]> = [
      ['ArrowRight', '1:33'],
      ['ArrowUp', '1:43'],
      ['ArrowLeft', '1:33'],
      ['ArrowDown', '1:23'],
      ['PageUp', '2:23'],
      ['PageDown', '1:23'],
      ['End', '4:04'],
      ['PageUp', '4:04'],
      ['Home', '0:00'],
      ['ArrowLeft', '0:00'],
    ];
    for (const [key, shown] of steps) {
      fireEvent.keyDown(slider(), { key });
      expect(valueText(), key).toBe(`${shown} of 4:05`);
    }
  });

  // Verifies: FR-AUDIO-017, IR-AUDIO-003
  it('commits one seek half a second after the last key press, and Escape drops an unsent one', async () => {
    vi.useFakeTimers();
    const onSeek = vi.fn();
    renderSlider(onSeek);
    const wait = (ms: number) =>
      act(async () => {
        vi.advanceTimersByTime(ms);
        await Promise.resolve();
      });
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    await wait(400);
    fireEvent.keyDown(slider(), { key: 'PageUp' });
    await wait(SEEK_COMMIT_DELAY_MS - 1);
    expect(onSeek).not.toHaveBeenCalled();
    await wait(1);
    expect(onSeek).toHaveBeenCalledTimes(1);
    expect(onSeek).toHaveBeenCalledWith(153_000);
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    fireEvent.keyDown(slider(), { key: 'Escape' });
    expect(valueText()).toBe('1:23 of 4:05');
    await wait(2 * SEEK_COMMIT_DELAY_MS);
    expect(onSeek).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-016 (a click jumps; never optimistic beyond the preview)
  it('jumps to a clicked place and shows the preview until the seek is answered', async () => {
    layTrack();
    let answer: () => void = () => undefined;
    const onSeek = vi.fn(() => new Promise<void>((resolve) => (answer = resolve)));
    const { rerender } = renderSlider(onSeek);
    fireEvent.pointerDown(hitArea(), { button: 0, pointerId: 1, clientX: 100 });
    expect(valueText()).toBe('2:02 of 4:05');
    expect(onSeek).not.toHaveBeenCalled();
    fireEvent.pointerUp(hitArea(), { button: 0, pointerId: 1, clientX: 100 });
    await waitFor(() => expect(onSeek).toHaveBeenCalledWith(122_500));
    expect(valueText()).toBe('2:02 of 4:05');
    // The answer is a refusal that kept 1:23: the bar shows that again.
    await act(async () => {
      answer();
    });
    expect(valueText()).toBe('1:23 of 4:05');
    rerender(
      <PlaybackProgress positionMs={122_000} durationMs={DURATION} fileName="So What.flac" trackKey="b" onSeek={onSeek} />,
    );
    expect(valueText()).toBe('2:02 of 4:05');
  });

  // Verifies: FR-APP-016 (drag preview, one seek on release, Escape cancels)
  it('follows a drag with the elapsed text, seeks once on release, and cancels on Escape', async () => {
    layTrack();
    const onSeek = vi.fn();
    renderSlider(onSeek);
    fireEvent.pointerDown(hitArea(), { button: 0, pointerId: 1, clientX: 20 });
    fireEvent.pointerMove(hitArea(), { pointerId: 1, clientX: 150 });
    expect(valueText()).toBe('3:03 of 4:05');
    expect(onSeek).not.toHaveBeenCalled();
    fireEvent.pointerUp(hitArea(), { button: 0, pointerId: 1, clientX: 150 });
    await waitFor(() => expect(onSeek).toHaveBeenCalledTimes(1));
    expect(onSeek).toHaveBeenCalledWith(183_750);

    fireEvent.pointerDown(hitArea(), { button: 0, pointerId: 2, clientX: 40 });
    fireEvent.pointerMove(hitArea(), { pointerId: 2, clientX: 60 });
    fireEvent.keyDown(slider(), { key: 'Escape' });
    expect(valueText()).toBe('1:23 of 4:05');
    fireEvent.pointerMove(hitArea(), { pointerId: 2, clientX: 180 });
    fireEvent.pointerUp(hitArea(), { button: 0, pointerId: 2, clientX: 180 });
    await act(async () => {
      await Promise.resolve();
    });
    expect(onSeek).toHaveBeenCalledTimes(1);
    expect(valueText()).toBe('1:23 of 4:05');
  });

  // Verifies: FR-APP-016, NFR-APP-002 (display only without a duration or a seek handler; the bar line)
  it('stays display-only without a duration or a seek handler; the bar line loses aria-hidden only to seek', () => {
    const onSeek = vi.fn();
    const { container, rerender } = render(
      <PlaybackProgress positionMs={83_000} durationMs={null} fileName="So What.flac" onSeek={onSeek} />,
    );
    expect(screen.queryByRole('slider')).not.toBeInTheDocument();
    expect(container).toHaveTextContent('1:23');
    rerender(<PlaybackProgress positionMs={83_000} durationMs={DURATION} fileName="So What.flac" variant="line" />);
    expect(screen.queryByRole('slider')).not.toBeInTheDocument();
    expect(container.firstElementChild).toHaveAttribute('aria-hidden', 'true');
    rerender(
      <PlaybackProgress positionMs={83_000} durationMs={DURATION} fileName="So What.flac" variant="line" onSeek={onSeek} />,
    );
    expect(slider()).not.toHaveAttribute('aria-hidden');
    expect(slider()).toHaveAttribute('aria-valuetext', '1:23 of 4:05');
  });

  // Verifies: FR-APP-016 (the position moves transforms only: no width or inset is written)
  it.each([
    [0, '-100%'],
    [2_450, '-99%'],
    [122_500, '-50%'],
    [DURATION, '0%'],
  ])('places fill and knob by one shift from the end at %i ms', (positionMs, shift) => {
    const { container } = render(
      <PlaybackProgress positionMs={positionMs} durationMs={DURATION} fileName="So What.flac" onSeek={vi.fn()} />,
    );
    const track = container.querySelector<HTMLElement>('[class*="track"]')!;
    expect(track.style.getPropertyValue('--progress-shift')).toBe(shift);
    for (const part of track.querySelectorAll<HTMLElement>('*')) {
      expect(part.getAttribute('style')).toBeNull();
    }
  });

  // Verifies: FR-APP-016 (BUG-133: a fill made anew from another element moved in from the end of the track)
  it.each(['default', 'line', 'stage'] as const)('keeps the fill in place while a skip takes the seek away (%s)', (variant) => {
    const props = { positionMs: 83_000, durationMs: DURATION, fileName: 'So What.flac', variant };
    const { container, rerender } = render(<PlaybackProgress {...props} onSeek={vi.fn()} />);
    const fill = container.querySelector('[class*="fill"]');
    expect(fill).toBeInTheDocument();
    rerender(<PlaybackProgress {...props} />);
    expect(container.querySelector('[class*="fill"]')).toBe(fill);
    rerender(<PlaybackProgress {...props} positionMs={0} trackKey="next" onSeek={vi.fn()} />);
    expect(container.querySelector('[class*="fill"]')).toBe(fill);
  });

  // Verifies: FR-APP-016 (BUG-058: the bar's seek line always shows a knob; none when it cannot seek)
  it('shows a knob on the bar line only when it is seekable', () => {
    const onSeek = vi.fn();
    const props = { positionMs: 83_000, durationMs: DURATION, fileName: 'So What.flac', variant: 'line' as const };
    const { container, rerender } = render(<PlaybackProgress {...props} />);
    expect(container.querySelector('[class*="thumb"]')).toBeNull();
    rerender(<PlaybackProgress {...props} onSeek={onSeek} />);
    expect(container.querySelector('[class*="thumb"]')).toBeInTheDocument();
    rerender(<PlaybackProgress {...props} durationMs={null} onSeek={onSeek} />);
    expect(container.querySelector('[class*="thumb"]')).toBeNull();
  });
});
