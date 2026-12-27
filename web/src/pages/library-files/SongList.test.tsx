import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LibraryEntry } from '../../api';
import { SongList } from './SongList';

const LIBRARY = '0193a5f2-7c1e-7000-8000-000000000601';
const SONGS: readonly LibraryEntry[] = Array.from({ length: 300 }, (_, index) => ({
  itemId: `s${index + 1}`,
  name: `Song ${index + 1}.flac`,
  type: 'file' as const,
  supported: index !== 1,
}));

beforeEach(() => {
  // jsdom has no layout: a window of 600 px.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(864);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(60);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('SongList', () => {
  // Verifies: FR-APP-017, NFR-APP-002
  it('starts a song where the last render says, builds only the rows in the page, and starts nothing without a place', async () => {
    const user = userEvent.setup({ delay: null });
    const started = vi.fn();
    const menus = vi.fn();
    const list = (place: string | null, isDisabled = false) => (
      <SongList
        sounds={false}
        aria-label="Songs"
        libraryId={LIBRARY}
        songs={SONGS}
        play={({ itemId, name }) => (place === null ? undefined : { label: `Play ${name} in ${place}`, isDisabled, onPress: () => started(`${itemId} in ${place}`) })}
        menu={({ itemId }) => {
          menus(itemId);
          return <button type="button">{`Menu ${itemId}`}</button>;
        }}
        currentId={null}
      />
    );
    const { rerender } = render(list(null));
    const press = async (index: number) => {
      screen.getAllByRole('row')[index]!.focus();
      await user.keyboard('{Enter}');
    };
    await press(0);
    expect(started).not.toHaveBeenCalled();
    rerender(list('Kitchen'));
    rerender(list('Studio'));
    await press(0);
    await press(1);
    expect(started.mock.calls).toEqual([['s1 in Studio']]);
    rerender(list('Studio', true));
    await press(0);
    expect(started).toHaveBeenCalledTimes(1);
    expect(new Set(menus.mock.calls.flat()).size).toBeLessThan(60);
  });
});
