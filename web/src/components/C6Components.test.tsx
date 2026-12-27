import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueueList, moveTarget, type QueueListItem } from './QueueList';
import { TransportControls } from './TransportControls';

// A pointer drag needs layout jsdom lacks: the drag tests drive the hooks' callbacks and read their options.
type DndOptions = Parameters<typeof import('react-aria-components').useDragAndDrop>[0];
const dnd = vi.hoisted(() => ({ options: null as null | DndOptions }));
vi.mock('react-aria-components', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-aria-components')>();
  return {
    ...actual,
    useDragAndDrop: (options: DndOptions) => {
      dnd.options = options;
      return actual.useDragAndDrop(options);
    },
  };
});

afterEach(() => {
  cleanup();
});

describe('TransportControls', () => {
  function renderControls(props: Partial<Parameters<typeof TransportControls>[0]> = {}) {
    const handlers = { onPause: vi.fn(), onResume: vi.fn(), onNext: vi.fn() };
    render(<TransportControls mode="playing" targetName="Patio" {...handlers} {...props} />);
    return handlers;
  }

  // Verifies: FR-AUDIO-017 (Pause/resume), FR-APP-016
  it('Pause becomes Resume in the same position and reports each press', async () => {
    const user = userEvent.setup();
    const handlers = renderControls();
    const toggle = screen.getByRole('button', { name: 'Pause playback on Patio' });
    expect(toggle).not.toHaveTextContent(/\S/); // no visible label, an icon with a tooltip
    await user.click(toggle);
    expect(handlers.onPause).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Play next song on Patio' })).toBeInTheDocument();
    cleanup();

    const resumed = renderControls({ mode: 'paused' });
    const resume = screen.getByRole('button', { name: 'Resume playback on Patio' });
    await user.click(resume);
    expect(resumed.onResume).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-AUDIO-017 (Next at end)
  it('reads Finish playback on the last item without a note under the row (BUG-060)', async () => {
    const user = userEvent.setup();
    const handlers = renderControls({ isLastItem: true });
    const next = screen.getByRole('button', {
      name: 'Finish playback on Patio: there is no next song',
    });
    expect(screen.queryByText(/This is the last song/)).not.toBeInTheDocument();
    await user.click(next);
    expect(handlers.onNext).toHaveBeenCalledTimes(1);
  });

  // Verifies: NFR-APP-002 (soft-disabled with the reason as text), FR-APP-006
  it('is aria-disabled with the reason beside it and presses do nothing', async () => {
    const user = userEvent.setup();
    const handlers = renderControls({ disabledReason: 'Available once playback has started.' });
    const toggle = screen.getByRole('button', { name: 'Pause playback on Patio' });
    expect(toggle).toHaveAttribute('aria-disabled', 'true');
    expect(toggle).not.toBeDisabled();
    expect(screen.getByText('Available once playback has started.')).toBeInTheDocument();
    await user.click(toggle);
    await user.click(screen.getByRole('button', { name: 'Play next song on Patio' }));
    expect(handlers.onPause).not.toHaveBeenCalled();
    expect(handlers.onNext).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-006 (pending label of a track change, all three inert)
  it('shows the pending label on the pressed button and makes the other inert', async () => {
    const user = userEvent.setup();
    const handlers = renderControls({ pending: 'next', isSlow: true });
    const next = screen.getByRole('button', { name: 'Going to the next song on Patio' });
    expect(next).toHaveAttribute('data-pending', 'true');
    const toggle = screen.getByRole('button', { name: 'Pause playback on Patio' });
    expect(toggle).toHaveAttribute('aria-disabled', 'true');
    expect(toggle).not.toHaveAttribute('data-pending');
    await user.click(toggle);
    await user.click(next);
    expect(handlers.onPause).not.toHaveBeenCalled();
    expect(handlers.onNext).not.toHaveBeenCalled();
    expect(screen.getByText('This is taking longer than expected.')).toBeInTheDocument();
  });

  // Verifies: FR-APP-016 (repeat cycles off, all, one; state in the name and aria-pressed)
  it('cycles repeat off, all, one, off with the state in the name', async () => {
    const user = userEvent.setup();
    const cases = [
      { repeatMode: 'off', name: 'Repeat is off on Patio. Switch to repeat all', next: 'all', pressed: 'false' },
      { repeatMode: 'all', name: 'Repeat all is on for Patio. Switch to repeat one', next: 'one', pressed: 'true' },
      { repeatMode: 'one', name: 'Repeat one is on for Patio. Switch repeat off', next: 'off', pressed: 'true' },
    ] as const;
    for (const c of cases) {
      const onRepeat = vi.fn();
      renderControls({ onRepeat, repeatMode: c.repeatMode });
      const button = screen.getByRole('button', { name: c.name });
      expect(button).toHaveAttribute('aria-pressed', c.pressed);
      expect(button.querySelector('svg')).toHaveAttribute('data-icon', c.repeatMode === 'one' ? 'repeat-1' : 'repeat');
      await user.click(button);
      expect(onRepeat).toHaveBeenCalledWith(c.next);
      cleanup();
    }
  });

  // Verifies: FR-AUDIO-017 (last file with repeat on is a plain Next)
  it('keeps "Finish playback" only with repeat off', () => {
    renderControls({ isLastItem: true, onRepeat: vi.fn(), repeatMode: 'off' });
    expect(screen.getByRole('button', { name: /Finish playback on Patio/ })).toBeInTheDocument();
    cleanup();
    renderControls({ isLastItem: true, onRepeat: vi.fn(), repeatMode: 'all' });
    expect(screen.getByRole('button', { name: 'Play next song on Patio' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-006 (pending Previous: it spins, all inert)
  it('makes every button inert while Previous is pending', async () => {
    const user = userEvent.setup();
    const onPrevious = vi.fn();
    const onRepeat = vi.fn();
    renderControls({ onPrevious, onRepeat, pending: 'previous', repeatMode: 'off' });
    const repeat = screen.getByRole('button', { name: 'Repeat is off on Patio. Switch to repeat all' });
    expect(repeat).toHaveAttribute('aria-disabled', 'true');
    expect(repeat).not.toHaveAttribute('data-pending');
    const previous = screen.getByRole('button', { name: 'Going to the previous song on Patio' });
    expect(previous).toHaveAttribute('data-pending', 'true');
    await user.click(previous);
    await user.click(repeat);
    expect(onPrevious).not.toHaveBeenCalled();
    expect(onRepeat).not.toHaveBeenCalled();
    cleanup();
    renderControls({ onPrevious, pending: 'previous' });
    expect(screen.getByRole('button', { name: 'Going to the previous song on Patio' })).toHaveAttribute(
      'data-pending',
      'true',
    );
  });
});

const ITEMS: QueueListItem[] = [
  { position: 0, name: 'Intro.flac' },
  { position: 1, name: 'So What.flac' },
  { position: 2, name: 'Moon.flac' },
  { position: 3, name: 'Blue.flac' },
  { position: 4, name: 'Moon.flac' },
];

describe('moveTarget', () => {
  it('turns a drop before or after a target into the final position', () => {
    expect(moveTarget(4, 2, 'before')).toBe(2);
    expect(moveTarget(4, 2, 'after')).toBe(3);
    expect(moveTarget(2, 4, 'before')).toBe(3);
    expect(moveTarget(2, 4, 'after')).toBe(4);
    expect(moveTarget(2, 3, 'before')).toBe(2);
  });
});

describe('QueueList', () => {
  function renderQueue(props: Partial<Parameters<typeof QueueList>[0]> = {}) {
    const handlers = { onMove: vi.fn(), onRemove: vi.fn(), onPlay: vi.fn() };
    render(<QueueList items={ITEMS} currentPosition={1} {...handlers} {...props} />);
    return handlers;
  }

  const queueRows = () => within(screen.getByRole('grid', { name: 'Queue' })).getAllByRole('row');

  // Verifies: FR-AUDIO-014 (Pending-item editing), FR-APP-016
  it('shows one list with the current file marked and handles and menus on pending rows only', () => {
    renderQueue();
    const rows = queueRows();
    expect(rows.map((row) => row.getAttribute('aria-label'))).toEqual([
      'Intro.flac, song 1 of 5',
      'Now, So What.flac, song 2 of 5',
      'Up next, Moon.flac, position 1 of 3',
      'Up next, Blue.flac, position 2 of 3',
      'Up next, Moon.flac, position 3 of 3',
    ]);
    expect(rows[1]).toHaveAttribute('aria-current', 'true');
    expect(screen.getByRole('button', { name: 'Drag Blue.flac to reorder' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Drag / })).toHaveLength(3);
    expect(screen.getAllByRole('button', { name: /^Actions for/ })).toHaveLength(3);
    expect(screen.queryByText(/Played/)).not.toBeInTheDocument();
    expect(rows.map((row) => row.getAttribute('draggable'))).toEqual(['false', 'false', 'true', 'true', 'true']);
  });

  // Verifies: FR-APP-016 (Queue as a playlist: pressing a song plays it)
  it('plays the pressed row by click and Enter, never from the handle, the menu or the current row', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue();
    const rows = queueRows();
    await user.click(rows[0]!);
    act(() => rows[3]!.focus());
    await user.keyboard('{Enter}');
    expect(handlers.onPlay.mock.calls).toEqual([[0], [3]]);
    handlers.onPlay.mockClear();
    await user.click(rows[1]!);
    act(() => rows[1]!.focus());
    await user.keyboard('{Enter}');
    // The handle's own button takes no pointer; a press lands on its wrapper.
    await user.click(screen.getByRole('button', { name: 'Drag Blue.flac to reorder' }).parentElement!);
    await user.click(screen.getByRole('button', { name: 'Actions for Blue.flac' }));
    await user.keyboard('{Escape}');
    expect(handlers.onPlay).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-016 (a viewer without edits sees the same list)
  it('draws the read-only list without handles, menus and row action', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue({ readOnly: true });
    const rows = queueRows();
    expect(rows).toHaveLength(5);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    await user.click(rows[3]!);
    act(() => rows[3]!.focus());
    await user.keyboard('{Enter}{Delete}');
    expect(handlers.onPlay).not.toHaveBeenCalled();
    expect(handlers.onRemove).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUDIO-014 (only pending items move or go)
  it('refuses drops and the Delete key at or before the current row', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue();
    const drop = (key: number, dropPosition: 'before' | 'after') =>
      dnd.options!.getDropOperation!({ type: 'item', key, dropPosition }, new Set() as never, ['move']);
    expect([drop(0, 'after'), drop(1, 'before'), drop(1, 'after'), drop(2, 'before'), drop(4, 'after')]).toEqual([
      'cancel',
      'cancel',
      'move',
      'move',
      'move',
    ]);
    const rows = queueRows();
    act(() => rows[1]!.focus());
    await user.keyboard('{Delete}');
    act(() => rows[0]!.focus());
    await user.keyboard('{Delete}');
    expect(handlers.onRemove).not.toHaveBeenCalled();
    act(() => rows[2]!.focus());
    await user.keyboard('{Delete}');
    expect(handlers.onRemove).toHaveBeenCalledWith(2);
  });

  // Verifies: NFR-APP-002 (focus survives the control that goes away)
  it('gives focus to the row whose menu button goes when it becomes current', async () => {
    const user = userEvent.setup();
    const handlers = { onMove: vi.fn(), onRemove: vi.fn() };
    const { rerender } = render(<QueueList items={ITEMS} currentPosition={1} {...handlers} />);
    act(() => queueRows()[2]!.focus());
    await user.tab();
    await user.tab();
    expect(screen.getAllByRole('button', { name: 'Actions for Moon.flac' })[0]).toHaveFocus();
    rerender(<QueueList items={ITEMS} currentPosition={2} {...handlers} />);
    expect(queueRows()[2]).toHaveFocus();
  });

  // Verifies: FR-AUDIO-014, NFR-APP-002 (keyboard alternative to dragging)
  it('moves a row down through its menu and reports it without reordering', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue();
    await user.click(screen.getAllByRole('button', { name: 'Actions for Moon.flac' })[0]!);
    await user.click(screen.getByRole('menuitem', { name: /Move down/ }));
    expect(handlers.onMove).toHaveBeenCalledWith(2, 3);
    expect(queueRows()[2]).toHaveAccessibleName('Up next, Moon.flac, position 1 of 3');
  });

  it('moves a row up and removes it through the menu', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue();
    await user.click(screen.getByRole('button', { name: 'Actions for Blue.flac' }));
    await user.click(screen.getByRole('menuitem', { name: /Move up/ }));
    expect(handlers.onMove).toHaveBeenCalledWith(3, 2);
    await user.click(screen.getByRole('button', { name: 'Actions for Blue.flac' }));
    await user.click(screen.getByRole('menuitem', { name: /Remove/ }));
    expect(handlers.onRemove).toHaveBeenCalledWith(3);
  });

  // Verifies: NFR-APP-002 (disabled items keep their reason as text)
  it('disables Move up on the first and Move down on the last with reasons', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue();
    await user.click(screen.getByRole('button', { name: 'Actions for Blue.flac' }));
    await user.keyboard('{Escape}');
    const buttons = screen.getAllByRole('button', { name: /^Actions for Moon.flac/ });
    await user.click(buttons[0]!);
    const up = screen.getByRole('menuitem', { name: /Move up/ });
    expect(up).toHaveAttribute('aria-disabled', 'true');
    expect(up).toHaveAccessibleName('Move up Already first.');
    await user.click(up);
    expect(handlers.onMove).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    await user.click(buttons[1]!);
    const down = screen.getByRole('menuitem', { name: /Move down/ });
    expect(down).toHaveAttribute('aria-disabled', 'true');
    expect(down).toHaveAccessibleName('Move down Already last.');
  });

  // Verifies: FR-APP-006 (edits are disabled while a track change runs)
  it('disables every edit while the list is busy', async () => {
    const user = userEvent.setup();
    const handlers = renderQueue({ isBusy: true });
    const rows = queueRows();
    expect(rows[3]).toHaveAccessibleName('Up next, Blue.flac, position 2 of 3');
    for (const button of screen.getAllByRole('button', { name: /^Actions for/ })) {
      expect(button).toBeDisabled();
    }
    act(() => rows[2]!.focus());
    await user.keyboard('{Delete}');
    expect(handlers.onRemove).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-006 (C6.14b: the drop starts the edit; the drag's end still reaches the parent)
  it('keeps the drag hooks on while a drag that made the list busy runs, and reports its end', () => {
    const onGestureChange = vi.fn();
    const handlers = { onMove: vi.fn(), onRemove: vi.fn(), onGestureChange };
    const { rerender } = render(<QueueList items={ITEMS} currentPosition={1} {...handlers} />);
    expect(dnd.options?.isDisabled).toBe(false);
    act(() => {
      dnd.options!.onDragStart!({ type: 'dragstart', keys: new Set([2]), x: 0, y: 0 });
    });
    expect(onGestureChange).toHaveBeenLastCalledWith('drag');
    // The list gets busy before the drag ends.
    rerender(<QueueList items={ITEMS} currentPosition={1} isBusy {...handlers} />);
    expect(dnd.options?.isDisabled).toBe(false);
    act(() => {
      dnd.options!.onDragEnd!({ type: 'dragend', keys: new Set([2]), x: 0, y: 0, dropOperation: 'move', isInternal: true });
    });
    expect(onGestureChange).toHaveBeenLastCalledWith(null);
    // No new drag starts while the list is busy.
    expect(dnd.options?.isDisabled).toBe(true);
  });

  // Verifies: NFR-APP-002 (queue.md "Keyboard and screen reader": Tab reaches the row's handle and menu button)
  it('moves Tab from a row to its handle and menu button; arrows move between rows', async () => {
    const user = userEvent.setup();
    renderQueue();
    const rows = queueRows();
    act(() => rows[3]!.focus());
    await user.keyboard('{ArrowDown}');
    expect(rows[4]).toHaveFocus();
    await user.keyboard('{ArrowUp}');
    expect(rows[3]).toHaveFocus();
    await user.tab();
    expect(screen.getByRole('button', { name: 'Drag Blue.flac to reorder' })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole('button', { name: 'Actions for Blue.flac' })).toHaveFocus();
  });
});
