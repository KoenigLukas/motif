import { useIntl } from 'react-intl';
import { type LibraryEntry, shownTitle } from '../../api';
import { type PlayAction, RowMenu, type RowMenuItem } from '../../components';
import { LoaderIcon, TrashIcon } from '../../icons';
import styles from './LibraryFiles.module.css';

export interface EntryMenuProps {
  readonly entry: LibraryEntry;
  /** "Add to queue", where the chosen place has a queue that takes it. */
  readonly append?: PlayAction | undefined;
  /** Move up and Move down (Manage, "My order"); absent: not offered. */
  readonly move?:
    | { readonly isFirst: boolean; readonly isLast: boolean; readonly isBusy: boolean; readonly onMove: (direction: 'up' | 'down') => void }
    | undefined;
  readonly onDelete?: ((entry: LibraryEntry) => void) | undefined;
}

/** The menu of a cover or a song. Without anything to offer it is not there. */
export function EntryMenu({ entry, append, move, onDelete }: EntryMenuProps) {
  const intl = useIntl();
  const items: RowMenuItem[] = [];
  if (append) {
    items.push({ id: 'append', label: intl.formatMessage({ id: 'libraryPlay.addToQueue' }), isDisabled: Boolean(append.isDisabled || append.isPending) });
  }
  if (move) {
    items.push(
      {
        id: 'up',
        label: intl.formatMessage({ id: 'libraries.files.moveUp' }),
        isDisabled: move.isFirst || move.isBusy,
        separatorBefore: items.length > 0,
        ...(move.isFirst ? { description: intl.formatMessage({ id: 'libraries.files.alreadyFirst' }) } : {}),
      },
      {
        id: 'down',
        label: intl.formatMessage({ id: 'libraries.files.moveDown' }),
        isDisabled: move.isLast || move.isBusy,
        ...(move.isLast ? { description: intl.formatMessage({ id: 'libraries.files.alreadyLast' }) } : {}),
      },
    );
  }
  if (onDelete) {
    items.push({
      id: 'delete',
      label: intl.formatMessage({ id: 'libraries.files.deleteItem' }, { name: entry.name }),
      icon: <TrashIcon size="sm" aria-hidden="true" />,
      destructive: true,
      separatorBefore: items.length > 0,
    });
  }
  if (items.length === 0) return null;
  return (
    <RowMenu
      label={intl.formatMessage({ id: 'libraries.files.actions' }, { name: shownTitle(entry.title, entry.name) })}
      items={items}
      triggerProps={{ 'data-entry-actions': entry.itemId }}
      icon={append?.isPending ? <LoaderIcon size="md" className={styles.spinner} /> : undefined}
      onAction={(id) => {
        if (id === 'append') append?.onPress();
        else if (id === 'delete') onDelete?.(entry);
        else if (id === 'up' || id === 'down') move?.onMove(id);
      }}
    />
  );
}
