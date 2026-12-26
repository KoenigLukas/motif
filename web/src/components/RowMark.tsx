import { useIntl } from 'react-intl';
import type { MessageId } from '../i18n';
import { AlertErrorIcon, AlertSuccessIcon, PencilIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './RowMark.module.css';

export type RowMarkKind = 'added' | 'removed' | 'unsaved';

const DEFAULT_LABEL = {
  added: 'components.rowMark.added',
  removed: 'components.rowMark.removed',
  unsaved: 'components.rowMark.unsaved',
} as const satisfies Record<RowMarkKind, MessageId>;

const MARK_CLASS: Record<RowMarkKind, string> = {
  added: styles.added ?? '',
  removed: styles.removed ?? '',
  unsaved: styles.unsaved ?? '',
};

const ROW_CLASS: Record<RowMarkKind, string> = {
  added: styles.rowAdded ?? '',
  removed: styles.rowRemoved ?? '',
  unsaved: styles.rowUnsaved ?? '',
};

export interface RowMarkProps {
  kind: RowMarkKind;
  /** Overrides the default text ("Added, not saved", "Will be removed, not saved", "Unsaved"). */
  label?: string;
  className?: string;
}

/** Text badge with an icon for a pending edit of one row (member editors, access editor). */
export function RowMark({ kind, label, className }: RowMarkProps) {
  const intl = useIntl();
  return (
    <span className={joinClasses(styles.mark, MARK_CLASS[kind], className)}>
      {kind === 'added' ? <AlertSuccessIcon size="sm" /> : null}
      {kind === 'removed' ? <AlertErrorIcon size="sm" /> : null}
      {kind === 'unsaved' ? <PencilIcon size="sm" /> : null}
      <span>{label ?? intl.formatMessage({ id: DEFAULT_LABEL[kind] })}</span>
    </span>
  );
}

/** Class for the row itself: a left border (solid, dashed) beside the text badge, never colour alone. */
export function rowMarkClassName(kind: RowMarkKind | undefined): string | undefined {
  return kind ? ROW_CLASS[kind] : undefined;
}

/** Class for the name of a row that will be removed (line-through). */
export const rowMarkStrikeClassName = styles.strike ?? '';
