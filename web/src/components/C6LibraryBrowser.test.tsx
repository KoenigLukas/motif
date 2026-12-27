import { useState } from 'react';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LibraryBreadcrumbs } from './LibraryBreadcrumbs';
import { LibraryBrowser, type LibraryBrowserProps, type LibraryEntryItem } from './LibraryBrowser';

beforeEach(() => {
  // jsdom has no layout: a page of 864 x 600 px for the windowed lists.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(864);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(60);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const ENTRIES: LibraryEntryItem[] = [
  { itemId: 'f1', name: 'Bootlegs', type: 'folder' },
  { itemId: 'a1', name: 'So What.flac', type: 'file', supported: true },
  { itemId: 'a2', name: 'notes.txt', type: 'file', supported: false },
  { itemId: 'a3', name: 'Blue in Green.mp3', type: 'file' },
];

function manyFiles(count: number): LibraryEntryItem[] {
  return Array.from({ length: count }, (_, i) => ({
    itemId: `m${i}`,
    name: i % 2 === 0 ? `Alpha ${i}.mp3` : `Beta ${i}.mp3`,
    type: 'file' as const,
  }));
}

function Harness(props: Partial<LibraryBrowserProps>) {
  const [selectedId, setSelectedId] = useState<string | null>(props.selectedId ?? null);
  return (
    <LibraryBrowser
      mode="start"
      libraryId="lib1"
      name="Live"
      isRoot={false}
      entries={ENTRIES}
      onOpenFolder={() => {}}
      sort="default"
      onSortChange={() => {}}
      {...props}
      selectedId={selectedId}
      onSelect={(id) => {
        setSelectedId(id);
        props.onSelect?.(id);
      }}
    />
  );
}

const songs = () => screen.getByRole('grid', { name: 'Songs in Live' });

describe('LibraryBrowser entries', () => {
  // Verifies: FR-AUDIO-013, FR-AUDIO-021
  it('shows folders as covers and files as song rows, and opens a folder', async () => {
    const onOpenFolder = vi.fn();
    render(<Harness onOpenFolder={onOpenFolder} />);
    expect(within(screen.getByRole('grid', { name: 'Folders in Live' })).getAllByRole('row')).toHaveLength(1);
    expect(within(songs()).getAllByRole('row')).toHaveLength(3);
    expect(songs()).toHaveAccessibleDescription('3 songs, 1 folder');
    await userEvent.click(screen.getByRole('button', { name: 'Open Bootlegs' }));
    expect(onOpenFolder).toHaveBeenCalledWith(expect.objectContaining({ itemId: 'f1' }));
  });

  // Verifies: FR-AUDIO-011
  it('shows an unsupported file as Not supported, focusable, and does not select it', async () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} />);
    const row = screen.getByRole('row', { name: 'Not supported, notes.txt' });
    expect(row).toHaveTextContent('Not supported. Not a supported audio file.');
    expect(row).toHaveAttribute('aria-disabled', 'true');
    expect(row.getAttribute('tabindex')).not.toBeNull();
    await userEvent.click(screen.getByText('notes.txt'));
    expect(onSelect).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUDIO-011, NFR-APP-002
  it('selects a supported file, says so in its name, and lets it go when pressed again', async () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} />);
    await userEvent.click(screen.getByText('So What.flac'));
    expect(onSelect).toHaveBeenLastCalledWith('a1');
    expect(screen.getByRole('row', { name: 'Audio file, So What.flac, selected' })).toHaveAttribute('aria-selected', 'true');
    await userEvent.click(screen.getByText('So What.flac'));
    expect(onSelect).toHaveBeenLastCalledWith(null);
  });

  // Verifies: FR-AUDIO-003, FR-AUDIO-013 (browse-library BL-6, BL-8; I6.6)
  it('does not keep an unsupported row disabled when the next folder reuses its row', async () => {
    const onSelect = vi.fn();
    const files = (prefix: string, supported: boolean): LibraryEntryItem[] =>
      Array.from({ length: 80 }, (_, i) => ({ itemId: `${prefix}${i + 1}`, name: `${prefix} ${i + 1}.wav`, type: 'file' as const, supported }));
    const { rerender } = render(<Harness entries={files('booklet', false)} onSelect={onSelect} />);
    expect(screen.getAllByRole('row')[0]).toHaveAttribute('aria-disabled', 'true');
    rerender(<Harness entries={files('track', true)} onSelect={onSelect} />);
    const rows = screen.getAllByRole('row');
    expect(rows.length).toBeLessThan(60);
    expect(rows.filter((row) => row.getAttribute('aria-disabled') === 'true')).toEqual([]);
    await userEvent.click(screen.getByText('track 1.wav'));
    expect(onSelect).toHaveBeenCalledWith('track1');
  });

  // Verifies: NFR-APP-001
  it('while loading: polite status, the previous folder kept; without one, gray covers', () => {
    const { rerender } = render(<Harness />);
    rerender(<Harness name="Studio" isLoading />);
    expect(screen.getByRole('status')).toHaveTextContent('Loading Studio.');
    expect(songs()).toBeInTheDocument();
    rerender(<Harness name="Studio" />);
    expect(screen.getByRole('grid', { name: 'Songs in Studio' })).toBeInTheDocument();
    expect(screen.queryByRole('status')).toBeNull();
    rerender(<Harness name="Studio" entries={undefined} isLoading />);
    expect(screen.getByRole('status')).toHaveTextContent('Loading Studio.');
    expect(screen.queryByRole('grid')).toBeNull();
  });

  // Verifies: FR-AUDIO-014
  it('offers everything here as one choice only where the host takes it', async () => {
    const onToggle = vi.fn();
    const { rerender } = render(<Harness whole={{ isChosen: false, onToggle }} />);
    const whole = screen.getByRole('button', { name: 'The whole folder' });
    expect(whole).toHaveAttribute('aria-pressed', 'false');
    await userEvent.click(whole);
    expect(onToggle).toHaveBeenCalledTimes(1);
    rerender(<Harness isRoot whole={{ isChosen: true, onToggle }} />);
    expect(screen.getByRole('button', { name: 'The whole library' })).toHaveAttribute('aria-pressed', 'true');
    rerender(<Harness mode="append" />);
    expect(screen.queryByRole('button', { name: /^The whole/ })).toBeNull();
  });
});

describe('LibraryBrowser filter', () => {
  // Verifies: NFR-APP-002
  it('shows the filter only from 30 entries', () => {
    const { rerender } = render(<Harness entries={manyFiles(29)} />);
    expect(screen.queryByLabelText('Filter this folder')).toBeNull();
    rerender(<Harness entries={manyFiles(30)} />);
    expect(screen.getByLabelText('Filter this folder')).toBeTruthy();
  });

  // Verifies: NFR-APP-002
  it('announces the count, reports it, and handles no match', async () => {
    const onFilter = vi.fn();
    render(<Harness entries={manyFiles(40)} onFilter={onFilter} />);
    const field = screen.getByLabelText('Filter this folder');
    await userEvent.type(field, 'alpha');
    expect(onFilter).toHaveBeenLastCalledWith(20);
    expect(screen.getByText('20 of 40 shown')).toBeTruthy();
    await userEvent.clear(field);
    expect(onFilter).toHaveBeenLastCalledWith(null);
    await userEvent.type(field, 'zzz');
    expect(screen.getByText('No names match.')).toBeTruthy();
    await userEvent.click(screen.getAllByRole('button', { name: 'Clear filter' }).at(-1)!);
    expect(screen.queryByText('No names match.')).toBeNull();
  });
});

describe('LibraryBreadcrumbs', () => {

  // Verifies: NFR-APP-002
  it('folds the middle levels into a More menu beyond four levels', async () => {
    const onNavigate = vi.fn();
    const trail = ['Music', 'A', 'B', 'C', 'D', 'E'].map((name) => ({ name }));
    render(<LibraryBreadcrumbs trail={trail} onNavigate={onNavigate} />);
    const path = screen.getByRole('navigation', { name: 'Path' });
    expect(within(path).queryByText('B')).toBeNull();
    await userEvent.click(within(path).getByRole('button', { name: 'More folders in the path' }));
    const items = screen.getAllByRole('menuitem').map((item) => item.textContent);
    expect(items).toEqual(['A', 'B', 'C']);
    await userEvent.click(screen.getByRole('menuitem', { name: 'B' }));
    expect(onNavigate).toHaveBeenCalledWith(2);
  });
});
