import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LibraryBrowser, type LibraryEntryItem } from './LibraryBrowser';

beforeEach(() => {
  // jsdom has no layout: give the virtualiser a viewport so rows render.
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(2000);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(64);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const ENTRIES: LibraryEntryItem[] = [
  { itemId: 'f1', name: 'Album', type: 'folder', coverItemId: 'c1' },
  { itemId: 'f2', name: 'Inbox', type: 'folder' },
  { itemId: 'a1', name: 'Track.mp3', type: 'file', supported: true, coverItemId: 'c2' },
  { itemId: 'a2', name: 'Plain.mp3', type: 'file', supported: true, title: 'Plain Song', artist: 'Marlow' },
];

describe('LibraryBrowser covers', () => {
  // Verifies: FR-AUDIO-021, FR-APP-016
  it('requests only the covers the entries announce and shows placeholders for the rest', () => {
    const { container } = render(
      <LibraryBrowser
        mode="preview"
        libraryId="lib1"
        name="Uploads"
        isRoot
        entries={ENTRIES}
        onOpenFolder={() => {}}
        sort="default"
        onSortChange={() => {}}
      />,
    );
    const sources = [...container.querySelectorAll('img')].map((img) => img.getAttribute('src'));
    expect(sources.sort()).toEqual([
      '/api/v1/libraries/lib1/covers/c1?size=small',
      '/api/v1/libraries/lib1/covers/c2?size=small',
    ]);
    expect(container.querySelectorAll('[data-cover="placeholder"]')).toHaveLength(2);
    // D-228: the title and the artist, as everywhere in the Library; untagged keeps its file name.
    const tagged = screen.getByRole('row', { name: 'Audio file, Plain Song' });
    expect(tagged).toHaveTextContent('Plain Song Marlow');
    expect(screen.getByText('Track.mp3')).toBeTruthy();
    // The preview chooses nothing.
    expect(tagged).not.toHaveAttribute('aria-selected');
  });
});
