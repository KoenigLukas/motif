import { useEffect, useRef } from 'react';
import { Button as RacButton, GridListItem, Menu, MenuItem, MenuTrigger, Popover, Text } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { CoverImage, EntityIcon, Link } from '../../components';
import overlay from '../../components/Overlay.module.css';
import { EllipsisVerticalIcon, GripVerticalIcon, TrashIcon } from '../../icons';
import { type LibraryEntry, shownTitle } from '../../api';
import styles from './LibraryFiles.module.css';

/** What a row needs to be reordered (Default sort, Manage; LF-12, LF-13). */
export interface EntryReorder {
  /** First and last row of the entry's own group: Move up / Move down are disabled there. */
  readonly first: boolean;
  readonly last: boolean;
  /** A save is in flight (for any row): the menu waits. */
  readonly isBusy: boolean;
  readonly onMove: (direction: 'up' | 'down') => void;
}

export interface EntryRowProps {
  readonly entry: LibraryEntry;
  /** The library of the row (its cover thumbnail). */
  readonly libraryId: string;
  /** The address of a folder entry (whole-row link). */
  readonly folderHref: string;
  /** Delete is offered (Manage on a writable library). */
  readonly canDelete: boolean;
  readonly onDelete: (entry: LibraryEntry) => void;
  /** Handle and Move up / Move down are offered. The menu is absent without any item. */
  readonly reorder?: EntryReorder;
}

/**
 * One entry of the folder (LF-5) as a row of the grid list: the drag handle (`slot="drag"`), the
 * thumbnail place, the name with its kind, and the row menu. A folder's name is the whole-row link.
 *
 * Row structure for the cover thumbnail (FEAT-021.19): the cell holds, in order, the handle,
 * `.entryIcon` (the thumbnail goes there, replacing the icon), `.entryLink` or `.entryText` (name and
 * kind), and the menu button.
 */
export function EntryRow({ entry, libraryId, folderHref, canDelete, onDelete, reorder }: EntryRowProps) {
  const intl = useIntl();
  const isFolder = entry.type === 'folder';
  const unsupported = !isFolder && entry.supported === false;
  const kind = isFolder
    ? 'libraries.files.kindFolder'
    : unsupported
      ? 'libraries.files.kindUnsupported'
      : 'libraries.files.kindFile';
  // D-228: the title tag first; the file name as small secondary text when it differs.
  const shown = shownTitle(entry.title, entry.name);
  const kindText = intl.formatMessage({ id: kind });
  const text = (
    <>
      <span className={styles.entryName}>{shown}</span>
      {/* The icon says folder or audio file; words only for an unsupported file and a file name
          that differs from the title (ADR 0119). */}
      {shown === entry.name ? null : <span className={styles.entryKind}>{entry.name}</span>}
      <span className={unsupported ? styles.entryKind : styles.visuallyHidden}>{kindText}</span>
    </>
  );
  const actions = intl.formatMessage({ id: 'libraries.files.actions' }, { name: shown });

  // After the menu closes without an action, focus goes back to its button (the grid would put it on the row).
  const buttonRef = useRef<HTMLButtonElement>(null);
  const acted = useRef(false);
  const stopWatch = useRef<(() => void) | null>(null);
  useEffect(() => () => stopWatch.current?.(), []);
  const returnFocus = () => {
    stopWatch.current?.();
    const button = buttonRef.current;
    const row = button?.closest('[role="row"]');
    if (!button || !row) {
      return;
    }
    const stop = () => {
      document.removeEventListener('focusin', onFocusIn);
      window.clearTimeout(check);
      window.clearTimeout(timer);
      stopWatch.current = null;
    };
    const onFocusIn = (event: FocusEvent) => {
      if (event.target === row) {
        stop();
        button.focus();
      }
    };
    const check = window.setTimeout(() => {
      if (document.activeElement === row || document.activeElement === document.body) {
        button.focus();
      }
    }, 0);
    const timer = window.setTimeout(stop, 300);
    document.addEventListener('focusin', onFocusIn);
    stopWatch.current = stop;
  };

  return (
    <GridListItem
      id={entry.itemId}
      textValue={shown}
      data-entry-id={entry.itemId}
      className={[
        styles.entry,
        isFolder ? styles.entryFolder : '',
        unsupported ? styles.entryUnsupported : '',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      {reorder ? (
        <RacButton
          slot="drag"
          className={styles.handle}
          aria-label={intl.formatMessage({ id: 'libraries.files.dragHandle' }, { name: shown })}
          data-entry-handle={entry.itemId}
        >
          <GripVerticalIcon size="md" />
        </RacButton>
      ) : null}
      {/* The thumbnail (FR-AUDIO-021): a cover when announced, the placeholder tile for an audio file without one; a folder without a cover keeps its icon, an unsupported file its file icon. */}
      <span className={styles.entryIcon} aria-hidden="true">
        {entry.coverItemId !== undefined || (!isFolder && !unsupported) ? (
          <CoverImage libraryId={libraryId} itemId={entry.coverItemId} size={40} />
        ) : isFolder ? (
          <EntityIcon kind="folder" size="md" />
        ) : (
          <EntityIcon kind="file" size="md" />
        )}
      </span>
      {isFolder ? (
        <Link variant="inline" href={folderHref} className={styles.entryLink} data-row-link>
          {text}
        </Link>
      ) : (
        <span className={styles.entryText}>{text}</span>
      )}
      {canDelete || reorder ? (
        <MenuTrigger
          onOpenChange={(open) => {
            if (open) {
              acted.current = false;
            } else if (!acted.current) {
              returnFocus();
            }
          }}
        >
          <RacButton ref={buttonRef} className={styles.menuButton} aria-label={actions} data-entry-actions={entry.itemId}>
            <EllipsisVerticalIcon size="md" />
          </RacButton>
          <Popover className={overlay.menu} placement="bottom end">
            <Menu
              aria-label={actions}
              disabledKeys={reorder ? [...(reorder.first || reorder.isBusy ? ['up'] : []), ...(reorder.last || reorder.isBusy ? ['down'] : [])] : []}
              onAction={(key) => {
                acted.current = true;
                if (key === 'delete') {
                  onDelete(entry);
                } else if (key === 'up' || key === 'down') {
                  reorder?.onMove(key);
                }
              }}
            >
              {reorder ? (
                <MenuItem id="up" className={overlay.menuItem} textValue={intl.formatMessage({ id: 'libraries.files.moveUp' })}>
                  <Text slot="label" className={styles.moveText}>
                    <span>{intl.formatMessage({ id: 'libraries.files.moveUp' })}</span>{' '}
                    {reorder.first ? <span className={styles.moveReason}>{intl.formatMessage({ id: 'libraries.files.alreadyFirst' })}</span> : null}
                  </Text>
                </MenuItem>
              ) : null}
              {reorder ? (
                <MenuItem id="down" className={overlay.menuItem} textValue={intl.formatMessage({ id: 'libraries.files.moveDown' })}>
                  <Text slot="label" className={styles.moveText}>
                    <span>{intl.formatMessage({ id: 'libraries.files.moveDown' })}</span>{' '}
                    {reorder.last ? <span className={styles.moveReason}>{intl.formatMessage({ id: 'libraries.files.alreadyLast' })}</span> : null}
                  </Text>
                </MenuItem>
              ) : null}
              {canDelete ? (
                <MenuItem
                  id="delete"
                  className={`${overlay.menuItem} ${overlay.menuItemDestructive}`}
                  textValue={intl.formatMessage({ id: 'libraries.files.deleteItem' }, { name: entry.name })}
                >
                  <TrashIcon size="sm" aria-hidden="true" />
                  <Text slot="label">{intl.formatMessage({ id: 'libraries.files.deleteItem' }, { name: entry.name })}</Text>
                </MenuItem>
              ) : null}
            </Menu>
          </Popover>
        </MenuTrigger>
      ) : null}
    </GridListItem>
  );
}
