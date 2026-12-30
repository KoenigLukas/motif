import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FolderGrid } from './FolderGrid';
import { SongRow } from './SongRow';

const LIBRARY = '0193a5f2-7c1e-7000-8000-000000000601';
const folders = (count: number) =>
  Array.from({ length: count }, (_, index) => ({ itemId: `f${index + 1}`, name: `Folder ${index + 1}`, type: 'folder' as const, coverItemId: `c${index + 1}` }));

beforeEach(() => {
  // jsdom has no layout: a page of 828 x 600 px, so the window shows a few rows of four.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(864);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(236);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('FolderGrid', () => {
  // Verifies: FR-APP-017, NFR-APP-002
  it('opens with the tile and starts with its own Play button', async () => {
    const user = userEvent.setup({ delay: null });
    const onOpen = vi.fn();
    const onPlay = vi.fn();
    render(
      <FolderGrid
        aria-label="Folders"
        libraryId={LIBRARY}
        folders={folders(3)}
        onOpen={({ name }) => onOpen(name)}
        play={({ name }) => ({ label: `Play ${name} in Kitchen`, onPress: () => onPlay(name), isDisabled: name === 'Folder 3' })}
        currentId="f2"
      />,
    );
    const open = screen.getByRole('button', { name: 'Open Folder 1' });
    const play = screen.getByRole('button', { name: 'Play Folder 1 in Kitchen' });
    expect(open.contains(play) || play.contains(open)).toBe(false);
    expect(within(open).getByText('Folder 1')).toBeInTheDocument();
    expect(open.querySelector('img')).toHaveAttribute('loading', 'lazy');
    await user.click(open);
    expect(onOpen.mock.calls).toEqual([['Folder 1']]);
    await user.click(play);
    expect(onPlay.mock.calls).toEqual([['Folder 1']]);
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Open Folder 2, paused' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Play Folder 3 in Kitchen' }));
    expect(onPlay).toHaveBeenCalledTimes(1);
    // With the keyboard: Enter on the tile opens it, Tab goes on to its Play button.
    screen.getAllByRole('row')[0]!.focus();
    await user.keyboard('{Enter}');
    expect(onOpen).toHaveBeenCalledTimes(2);
    await user.tab();
    expect(play).toHaveFocus();
  });

  // Verifies: FR-APP-017, NFR-APP-002
  it('shows and starts what the last render gave, for the same folders', async () => {
    const user = userEvent.setup({ delay: null });
    const same = folders(300);
    const started = vi.fn();
    const asked = vi.fn();
    const grid = (place: string, currentId: string | null) => (
      <FolderGrid
        aria-label="Folders"
        libraryId={LIBRARY}
        folders={same}
        onOpen={({ name }) => started(`open ${name} from ${place}`)}
        play={({ name }) => {
          asked(name);
          return { label: `Play ${name} in ${place}`, onPress: () => started(`${name} in ${place}`) };
        }}
        currentId={currentId}
        sounds
      />
    );
    const { rerender } = render(grid('Kitchen', null));
    rerender(grid('Studio', 'f1'));
    expect(screen.getByRole('button', { name: 'Open Folder 1, playing' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Play Folder 1 in Kitchen' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Play Folder 1 in Studio' }));
    screen.getAllByRole('row')[0]!.focus();
    await user.keyboard('{Enter}');
    expect(started.mock.calls).toEqual([['Folder 1 in Studio'], ['open Folder 1 from Studio']]);
    // Only the tiles in the page are asked for their buttons, also by the first layout, which has no width yet.
    expect(new Set(asked.mock.calls.flat()).size).toBeLessThan(40);
  });

  // Verifies: FR-AUDIO-021, NFR-APP-002
  it('keeps 300 folders in a window, and the arrow keys reach the last one', async () => {
    const user = userEvent.setup({ delay: null });
    render(<FolderGrid aria-label="Folders" libraryId={LIBRARY} folders={folders(300)} onOpen={() => undefined} />);
    const inPage = () => screen.getAllByRole('row').length;
    expect(inPage()).toBeLessThan(60);
    await user.tab();
    expect(screen.getByRole('row', { name: 'Folder 1' })).toHaveFocus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('row', { name: 'Folder 2' })).toHaveFocus();
    for (let row = 1; row < 75; row += 1) await user.keyboard('{ArrowDown}');
    expect(screen.getByRole('row', { name: 'Folder 298' })).toHaveFocus();
    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(screen.getByRole('row', { name: 'Folder 300' })).toHaveFocus();
    expect(inPage()).toBeLessThan(60);
  });

  // Verifies: NFR-APP-002
  it('hands the focus to a folder outside the window', async () => {
    const grid = (focusItemId: string | null) => (
      <FolderGrid aria-label="Folders" libraryId={LIBRARY} folders={folders(300)} onOpen={() => undefined} focusItemId={focusItemId} />
    );
    const { rerender } = render(grid(null));
    expect(screen.queryByRole('row', { name: 'Folder 250' })).toBeNull();
    rerender(grid('f250'));
    expect(await screen.findByRole('row', { name: 'Folder 250' })).toHaveFocus();
  });
});

describe('SongRow', () => {
  const song = { itemId: 's1', name: '01 Harbour.mp3', type: 'file' as const };

  // Verifies: FR-APP-017, FR-AUDIO-011
  it('plays on a press, shows the file name without a title, and never offers an unsupported file', async () => {
    const user = userEvent.setup({ delay: null });
    const onPress = vi.fn();
    const play = { label: 'Play it in Kitchen', onPress };
    const { rerender } = render(<SongRow libraryId={LIBRARY} entry={{ ...song, title: 'Harbour Lights', artist: 'Marlow' }} play={play} actions={<button type="button">More</button>} />);
    const row = screen.getByRole('button', { name: 'Play it in Kitchen' });
    expect(row).toHaveTextContent('Harbour Lights Marlow');
    expect(row).not.toContainElement(screen.getByRole('button', { name: 'More' }));
    await user.click(row);
    expect(onPress).toHaveBeenCalledTimes(1);
    rerender(<SongRow libraryId={LIBRARY} entry={song} play={play} />);
    expect(screen.getByRole('button')).toHaveTextContent('01 Harbour.mp3');
    rerender(<SongRow libraryId={LIBRARY} entry={{ ...song, supported: false }} play={play} />);
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByText('Not supported. Not a supported audio file.')).toBeInTheDocument();
  });
});
