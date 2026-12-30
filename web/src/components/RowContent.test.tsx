import { render, screen } from '@testing-library/react';
import { GridList, GridListItem } from 'react-aria-components';
import { describe, expect, it, vi } from 'vitest';
import { listRow, RowContent, RowContents, RowElement } from './RowContent';

describe('a long list with listRow', () => {
  // Verifies: FR-APP-016, NFR-APP-002
  it('builds a row again only for the item whose state changed, and shows what the last render gave', () => {
    const songs = Array.from({ length: 30 }, (_, index) => ({ id: `s${index}`, title: `Song ${index}` }));
    const built = vi.fn();
    const list = (current: number, word: string) => (
      <RowContents
        render={({ item }: { readonly item: (typeof songs)[number]; readonly state: number }) => `${item.title} ${word}`}
        attributes={({ state }: { readonly item: (typeof songs)[number]; readonly state: number }) => (state === 1 ? { 'aria-current': true } : {})}
      >
        <GridList aria-label="Queue" items={songs.map((song, index) => listRow(song, index === current ? 1 : 0))}>
          {(row) => {
            built(row.item.id);
            return (
              <GridListItem id={row.item.id} textValue={row.item.title} render={(props) => <RowElement {...props} item={row} />}>
                <RowContent item={row} />
              </GridListItem>
            );
          }}
        </GridList>
      </RowContents>
    );
    const { rerender } = render(list(0, 'plays'));
    expect(screen.getByRole('row', { current: true })).toHaveTextContent('Song 0 plays');
    built.mockClear();
    rerender(list(1, 'is paused'));
    expect(screen.getByRole('row', { current: true })).toHaveTextContent('Song 1 is paused');
    expect(screen.getByText('Song 29 is paused')).toBeInTheDocument();
    expect(new Set(built.mock.calls.flat())).toEqual(new Set(['s0', 's1']));
  });
});
