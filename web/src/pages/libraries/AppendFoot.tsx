import { useId, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { Button } from '../../components';
import styles from './LibraryBrowserPane.module.css';

/** What can be added: a song, or everything in the folder or playlist that is open. */
export interface AppendFootChoice {
  readonly kind: 'file' | 'folder';
  readonly name: string;
}

export interface AppendFootProps<T extends AppendFootChoice> {
  readonly statusMessage: string | undefined;
  readonly option: ReactNode;
  readonly isPending: boolean;
  /** The picked file. */
  readonly file: T | null;
  /** The open folder or playlist, when it can be added whole. */
  readonly folder: T | null;
  readonly filtered?: number | null;
  readonly onAdd: (choice: T) => void;
  readonly onDone: () => void;
}

/** The foot of the append dialog: add the picked file or the open folder, and Done (QU-11, BL-8, BL-9a). */
export function AppendFoot<T extends AppendFootChoice>({ statusMessage, option, isPending, file, folder, filtered, onAdd, onDone }: AppendFootProps<T>) {
  const intl = useIntl();
  const reasonId = useId();
  const [pressed, setPressed] = useState<AppendFootChoice['kind'] | null>(null);
  const add = (choice: T | null) => {
    if (!choice) return;
    setPressed(choice.kind);
    onAdd(choice);
  };
  const hasReason = !file && !folder && !isPending;
  return (
    <div className={styles.foot}>
      {statusMessage ? (
        <p role="status" className={styles.note}>
          {statusMessage}
        </p>
      ) : null}
      {hasReason && !statusMessage ? (
        <p id={reasonId} className={styles.note}>
          {intl.formatMessage({ id: 'playback.append.reason' })}
        </p>
      ) : null}
      {option}
      <div className={styles.actions}>
        <Button variant="quiet" onPress={onDone}>
          {intl.formatMessage({ id: 'common.action.done' })}
        </Button>
        {folder ? (
          <Button
            variant="secondary"
            isPending={isPending && pressed === 'folder'}
            isDisabled={isPending && pressed !== 'folder'}
            onPress={() => add(folder)}
          >
            {filtered
              ? intl.formatMessage({ id: 'components.library.addAllNotOnly' }, { name: folder.name, count: filtered })
              : intl.formatMessage({ id: 'components.library.addAll' }, { name: folder.name })}
          </Button>
        ) : null}
        <Button
          variant="primary"
          aria-describedby={hasReason ? reasonId : undefined}
          isPending={isPending && pressed === 'file'}
          isDisabled={!file || (isPending && pressed !== 'file')}
          onPress={() => add(file)}
        >
          {intl.formatMessage({ id: 'components.library.addFile' })}
        </Button>
      </div>
    </div>
  );
}
