import { useEffect, useRef } from 'react';
import { DropIndicator, GridList, useDragAndDrop } from 'react-aria-components';
import { EntryRow, type EntryReorder } from './EntryRow';
import styles from './LibraryFiles.module.css';
import { dropOrder, groupRange, sameGroup, stepEntry } from './reorder';
import type { LibraryEntry } from '../../api';

/** How a move was asked for: a menu item (it keeps focus on the row menu) or the handle. */
export type MoveVia = 'up' | 'down' | 'handle';

export interface EntryListProps {
  readonly label: string;
  /** The library of the rows (their cover thumbnails, FR-AUDIO-021). */
  readonly libraryId: string;
  readonly entries: readonly LibraryEntry[];
  readonly folderHref: (id: string) => string;
  readonly canDelete: boolean;
  readonly onDelete: (entry: LibraryEntry) => void;
  /** Handles and Move up / Move down are offered (Default sort with Manage). */
  readonly canReorder: boolean;
  /** The order goes back to names: no move until the answer. */
  readonly isBusy: boolean;
  /** The whole folder in the new order; the owner shows it at once (LF-12). */
  readonly onReorder: (next: readonly LibraryEntry[], movedId: string, via: MoveVia) => void;
}

/**
 * "Arrange": the entries of the folder (LF-5) as a RAC `GridList` with `useDragAndDrop`, the way the queue is
 * (LF-12, LF-13): the handle is a `Button slot="drag"`, the keyboard drag and its announcements are
 * React Aria's, and Move up / Move down are in the row menu. Moves stay inside the entry's group;
 * a drop is resolved by entry ID against the entries as they are at the drop, never by an index
 * taken when the drag began (LF-16).
 */
export function EntryList({ label, libraryId, entries, folderHref, canDelete, onDelete, canReorder, isBusy, onReorder }: EntryListProps) {
  const entriesRef = useRef(entries);
  useEffect(() => {
    entriesRef.current = entries;
  });
  const draggedRef = useRef<string | null>(null);

  const { dragAndDropHooks } = useDragAndDrop({
    isDisabled: isBusy || !canReorder,
    getItems: (keys) => [...keys].map((key) => ({ 'text/plain': String(key) })),
    getAllowedDropOperations: () => ['move'],
    onDragStart: (event) => {
      draggedRef.current = [...event.keys][0] === undefined ? null : String([...event.keys][0]);
    },
    onDragEnd: () => {
      draggedRef.current = null;
    },
    // Only the gap before or after a row of the dragged entry's own group is a target.
    getDropOperation: (target) => {
      const dragged = draggedRef.current;
      if (target.type !== 'item' || target.dropPosition === 'on' || dragged === null) {
        return 'cancel';
      }
      return sameGroup(entriesRef.current, dragged, String(target.key)) ? 'move' : 'cancel';
    },
    onReorder: (event) => {
      const keys = [...event.keys];
      const [moved] = keys;
      if (keys.length !== 1 || moved === undefined || event.target.dropPosition === 'on') {
        return;
      }
      const next = dropOrder(entriesRef.current, String(moved), String(event.target.key), event.target.dropPosition);
      if (next) {
        onReorder(next, String(moved), 'handle');
      }
    },
    renderDropIndicator: (target) => (
      <DropIndicator target={target} className={styles.dropIndicator}>
        <span className={styles.dropLine} />
      </DropIndicator>
    ),
  });

  const menuMove = (itemId: string, direction: 'up' | 'down') => {
    const next = stepEntry(entries, itemId, direction);
    if (next) onReorder(next, itemId, direction);
  };

  return (
    <GridList
      aria-label={label}
      className={styles.entryList}
      // The handle and the menu button are reached with Tab; the arrows move between rows.
      keyboardNavigationBehavior="tab"
      // Always passed: a GridList cannot switch its drag hooks on and off; `isDisabled` does that.
      dragAndDropHooks={dragAndDropHooks}
      items={entries.map((entry) => ({ ...entry, id: entry.itemId }))}
      renderEmptyState={() => null}
    >
      {(entry) => {
        const index = entries.findIndex((e) => e.itemId === entry.itemId);
        let reorder: EntryReorder | undefined;
        if (canReorder) {
          const { start, end } = groupRange(entries, index);
          reorder = {
            first: index === start,
            last: index === end - 1,
            isBusy,
            onMove: (direction) => menuMove(entry.itemId, direction),
          };
        }
        return (
          <EntryRow
            entry={entries[index] ?? entry}
            libraryId={libraryId}
            folderHref={folderHref(entry.itemId)}
            canDelete={canDelete}
            onDelete={onDelete}
            reorder={reorder}
          />
        );
      }}
    </GridList>
  );
}
