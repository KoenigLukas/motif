import { useEffect, useRef, type JSX, type ReactNode } from 'react';
import {
  GridLayout,
  GridList,
  GridListItem,
  Size,
  Virtualizer,
  type GridLayoutOptions,
  type GridListRenderProps,
} from 'react-aria-components';
import { CoverTile, type PlayAction } from './CoverTile';
import type { LibraryEntryItem } from './LibraryBrowser';
import { RowContent, RowContents } from './RowContent';
import { useLatest } from '../hooks/useTimers';
import styles from './FolderGrid.module.css';

/** From this many folders on only the tiles near the visible part are in the page. */
export const FOLDER_WINDOW_THRESHOLD = 60;

// The measures of FolderGrid.module.css: a windowed grid places its tiles itself, and must look the same.
const NARROW = 560;
const measures = (width: number) => (width < NARROW ? { tile: 102, gap: 12 } : { tile: 172, gap: 18 });
const ROW_GAP = 24;
/** The name in one line and the space above it: an estimate, each row is measured. */
const NAME_HEIGHT = 30;
/**
 * The last grid: its width in which window, and how high its rows were on average down to the last one measured.
 * With them the next grid puts a tile where it stood before, so a page found again shows the same covers (ADR 0172).
 */
let seen = { window: 0, outer: 0, height: 0 };

/**
 * React Aria's grid layout with the columns of the style sheet. The library keeps a gap around the grid
 * and spreads what is left between the columns; the list is wider by that gap (negative margins), and
 * the tiles take all the room, so the outer edges are those of the grid without a window.
 */
class CoverLayout<T> extends GridLayout<T> {
  override update(context: Parameters<GridLayout<T>['update']>[0]): void {
    // The first layout comes before the list has a width. The library keeps the height of its tiles as the estimate
    // for the next one: tiles without a width would be flat, and a hundred of them would fit into the window.
    const guess = seen.window === window.innerWidth ? seen.outer : window.innerWidth;
    const outer = this.virtualizer?.size.width || guess;
    // Without a layout (a test page) the width is not finite: the library's own defaults do.
    if (!Number.isFinite(outer)) {
      super.update(context);
      return;
    }
    const { gap } = measures(outer - 2 * measures(0).gap);
    const width = Math.max(0, outer - 2 * gap);
    const { tile } = measures(width);
    const columns = Math.max(1, Math.floor((width + gap) / (tile + gap)));
    const side = Math.max(1, Math.floor((width - (columns - 1) * gap) / columns));
    const tileSize = new Size(side, seen.outer === outer ? seen.height : side + NAME_HEIGHT);
    const layoutOptions: GridLayoutOptions = {
      ...context.layoutOptions,
      minItemSize: tileSize,
      maxItemSize: tileSize,
      minSpace: new Size(gap, ROW_GAP),
      maxColumns: columns,
    };
    super.update({ ...context, layoutOptions });
    // The mean of the rows down to the last one measured: they take as much room next time.
    let [index, measured] = [0, -1];
    let end = 0;
    for (const key of this.virtualizer?.collection.getKeys() ?? []) {
      const tile = this.getLayoutInfo(key);
      if (tile && !tile.estimatedSize) [measured, end] = [index, tile.rect.maxY];
      index += 1;
    }
    if (measured >= 0) seen = { window: window.innerWidth, outer, height: end / (Math.floor(measured / columns) + 1) - ROW_GAP };
  }
}

export interface FolderGridProps {
  /** Names the grid: "Folders in Music". */
  readonly 'aria-label': string;
  readonly libraryId: string;
  /** The folders in the order to show. */
  readonly folders: readonly LibraryEntryItem[];
  readonly onOpen: (folder: LibraryEntryItem) => void;
  /** The Play button of a tile; undefined: none. */
  readonly play?: ((folder: LibraryEntryItem) => PlayAction | undefined) | undefined;
  /** The menu button of a tile. */
  readonly menu?: ((folder: LibraryEntryItem) => ReactNode) | undefined;
  readonly selectedId?: string | null;
  /** The folder whose songs play in the chosen place. */
  readonly currentId?: string | null;
  /** The songs of the current folder are heard now, not paused. */
  readonly sounds?: boolean;
  /** Moves the focus to this folder once, wherever it stands (going up, or after a removal). */
  readonly focusItemId?: string | null;
}

export interface CoverGridProps<T extends object> {
  readonly 'aria-label': string;
  readonly items: readonly T[];
  readonly idOf: (item: T) => string;
  readonly textOf: (item: T) => string;
  readonly onOpen: (item: T) => void;
  /** The tile of an item; pass it `isInGrid`. */
  readonly tile: (item: T) => ReactNode;
  readonly focusItemId?: string | null;
}

/**
 * Covers in as many columns as fit. One tab stop: the arrow keys move between the tiles in both
 * directions, Enter opens, Tab goes on to the buttons of the tile. It scrolls with the page or dialog.
 */
export function CoverGrid<T extends object>({ 'aria-label': label, items, idOf, textOf, onOpen, tile, focusItemId = null }: CoverGridProps<T>) {
  const open = useLatest(onOpen);
  const windowed = items.length >= FOLDER_WINDOW_THRESHOLD;
  const grid = (
    <GridList
      aria-label={label}
      layout="grid"
      // The list keeps a tile as long as its item is the same object; what a tile shows comes from RowContents.
      items={items}
      className={windowed ? styles.window : styles.grid}
      render={(props, { state }) => <GridRoot {...props} state={state} focusItemId={focusItemId} />}
    >
      {(item) => (
        <GridListItem id={idOf(item)} textValue={textOf(item)} className={styles.cell} onAction={() => open.current(item)}>
          <RowContent item={item} />
        </GridListItem>
      )}
    </GridList>
  );
  return (
    <RowContents render={tile}>
      <div className={styles.frame}>{windowed ? <Virtualizer layout={CoverLayout}>{grid}</Virtualizer> : grid}</div>
    </RowContents>
  );
}

/** Folders as covers (`CoverGrid`). */
export function FolderGrid({
  'aria-label': label,
  libraryId,
  folders,
  onOpen,
  play,
  menu,
  selectedId = null,
  currentId = null,
  sounds = false,
  focusItemId = null,
}: FolderGridProps) {
  return (
    <CoverGrid
      aria-label={label}
      items={folders}
      idOf={(folder) => folder.itemId}
      textOf={(folder) => folder.name}
      onOpen={onOpen}
      focusItemId={focusItemId}
      tile={(folder) => (
        <CoverTile
          isInGrid
          libraryId={libraryId}
          name={folder.name}
          coverItemId={folder.coverItemId}
          onOpen={() => onOpen(folder)}
          play={play?.(folder)}
          menu={menu?.(folder)}
          isSelected={folder.itemId === selectedId}
          isCurrent={folder.itemId === currentId}
          sounds={sounds}
        />
      )}
    />
  );
}

type GridRootProps = JSX.IntrinsicElements['div'] & Pick<GridListRenderProps, 'state'> & { readonly focusItemId: string | null };

/** The element of the grid. It hands the focus to an item once, also to one outside the window. */
function GridRoot({ state, focusItemId, ...props }: GridRootProps) {
  const done = useRef<string | null>(null);
  useEffect(() => {
    if (focusItemId === null) {
      done.current = null;
    } else if (done.current !== focusItemId && state.collection.getItem(focusItemId)) {
      done.current = focusItemId;
      state.selectionManager.setFocused(true);
      state.selectionManager.setFocusedKey(focusItemId);
    }
  }, [focusItemId, state]);
  return <div {...props} />;
}
