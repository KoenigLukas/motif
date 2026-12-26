import { fireEvent, render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { coverUrl } from './CoverImage';
import { LibraryTile } from './LibraryTile';

const url = (itemId: string) => coverUrl('library-a', itemId);
const img = (container: HTMLElement, itemId: string) => container.querySelector(`img[src="${url(itemId)}"]`);
const load = (container: HTMLElement, itemId: string) => fireEvent.load(img(container, itemId)!);
const fail = (container: HTMLElement, itemId: string) => fireEvent.error(img(container, itemId)!);
/** The covers on view, front first; empty while the drawn records show. */
const onView = (container: HTMLElement) =>
  [...container.querySelectorAll('img[data-place]')]
    .sort((a, b) => Number(a.getAttribute('data-place')) - Number(b.getAttribute('data-place')))
    .map((element) => element.getAttribute('src'));
const covered = (container: HTMLElement) => container.firstElementChild!.hasAttribute('data-covered');
const tile = (covers?: readonly string[]) => <LibraryTile libraryId="library-a" covers={covers} />;

describe('LibraryTile (ADR 0119)', () => {
  // Verifies: FR-APP-017, NFR-APP-002 (one library, one picture; decorative)
  it('draws the same records for the same library and others for another one', () => {
    const drawn = (id: string) => render(<LibraryTile libraryId={id} />).container.innerHTML;
    expect(drawn('library-a')).toBe(drawn('library-a'));
    expect(drawn('library-a')).not.toBe(drawn('library-b'));
    const { container } = render(<LibraryTile libraryId="library-a" />);
    expect(container.firstElementChild).toHaveAttribute('aria-hidden', 'true');
  });

  // Verifies: FR-AUDIO-021
  it('keeps the records until all three newest covers have loaded, then shows them newest first', () => {
    const { container } = render(tile(['one', 'two', 'three', 'four']));
    expect(container.querySelectorAll('img')).toHaveLength(3);
    expect([...container.querySelectorAll('img')].every((element) => element.getAttribute('alt') === '')).toBe(true);
    load(container, 'three');
    load(container, 'one');
    expect(covered(container)).toBe(false);
    expect(onView(container)).toEqual([]);
    load(container, 'two');
    expect(covered(container)).toBe(true);
    expect(onView(container)).toEqual([url('one'), url('two'), url('three')]);
  });

  // Verifies: FR-AUDIO-021
  it.each([
    { name: 'closes up over one that fails', fails: ['one'], shown: ['two', 'three'] },
    { name: 'stays with the drawn records when every cover fails', fails: ['one', 'two', 'three'], shown: [] },
  ])('$name', ({ fails, shown }) => {
    const { container } = render(tile(['one', 'two', 'three']));
    for (const id of ['one', 'two', 'three']) {
      (fails.includes(id) ? fail : load)(container, id);
    }
    expect(onView(container)).toEqual(shown.map(url));
    expect(covered(container)).toBe(shown.length > 0);
    expect(container.querySelectorAll('img')).toHaveLength(shown.length);
  });

  // Verifies: FR-AUDIO-021
  it('requests no picture for a library without newest covers', () => {
    const { container } = render(tile());
    expect(container.querySelector('img')).toBeNull();
    expect(covered(container)).toBe(false);
  });

  // Verifies: FR-AUDIO-021
  it('holds the old covers until a changed list has loaded, retrying one that had failed', () => {
    const { container, rerender } = render(tile(['one', 'two']));
    fail(container, 'one');
    load(container, 'two');
    rerender(tile(['new', 'one', 'two']));
    expect(onView(container)).toEqual([url('two')]);
    load(container, 'new');
    expect(onView(container)).toEqual([url('two')]);
    load(container, 'one');
    expect(onView(container)).toEqual([url('new'), url('one'), url('two')]);
    rerender(tile(['two', 'new']));
    expect(onView(container)).toEqual([url('two'), url('new')]);
    rerender(tile([]));
    expect(covered(container)).toBe(false);
  });
});
