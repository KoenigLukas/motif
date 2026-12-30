import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type JSX,
  type KeyboardEvent,
  type ReactNode,
  type SyntheticEvent,
} from 'react';
import { useIntl } from 'react-intl';
import {
  Button as RacButton,
  DropIndicator,
  GridList,
  GridListItem,
  ListLayout,
  Virtualizer,
  useDragAndDrop,
} from 'react-aria-components';
import { useLatest } from '../hooks/useTimers';
import { CloseIcon } from '../icons/controls';
import { LevelMeter } from './LevelMeter';
import { AlertWarningIcon } from '../icons/status';
import { GripVerticalIcon } from '../icons/queue';
import { joinClasses } from './classNames';
import { listRow, RowContent, RowContents, RowElement } from './RowContent';
import { RowMenu } from './RowMenu';
import styles from './QueueList.module.css';
import vhStyles from './visuallyHidden.module.css';

export interface QueueListItem {
  /** The contract's position: the key of every edit. Rows are keyed by it, so duplicates stay distinct. */
  position: number;
  /** The shown name: the title tag, else the file name (D-228); never a host path. */
  name: string;
  /** D-228: the artist tag, drawn on the trail line before the trail; none when the file has none. */
  artist?: string;
  /** FEAT-021: the 40 px cover (a `CoverImage`) drawn before the name; a decoration. */
  cover?: ReactNode;
  /** D-207: where the file comes from ("Music / Album"), drawn under the name; none when unknown. */
  trail?: string;
  /** D-207: why the item was skipped ("Skipped: it could not be read"), drawn under its name. */
  error?: string;
}

/** The row's text, with its cover before it (FR-AUDIO-021) and the artist (D-228) and trail (D-207) under the name. */
function RowBody({ cover, artist, trail, children }: { cover: ReactNode; artist?: string; trail?: string; children: ReactNode }) {
  const line = [artist, trail].filter(Boolean).join(' · ');
  return (
    <span className={styles.body}>
      {cover}
      <span className={styles.text}>
        {children}
        {line ? <span className={styles.trail}>{line}</span> : null}
      </span>
    </span>
  );
}

/** A press on a row's own control (handle, menu) must never reach the row, which would play it. */
const stop = (event: SyntheticEvent) => event.stopPropagation();
const OWN_CONTROL = { onPointerDown: stop, onMouseDown: stop, onClick: stop };

export interface QueueListProps {
  /** The whole ordered queue in the server's order, played items included (assumption G2). */
  items: readonly QueueListItem[];
  /** Position of the current item. */
  currentPosition: number;
  /** The music sounds now: the current item has the moving mark in place of its number. */
  sounds?: boolean;
  /** Position of the played row that failed ("Skipped"). */
  skippedPosition?: number;
  /** Another request is in flight (a transport action): edits and playing are disabled, the list is aria-busy. */
  isBusy?: boolean;
  /** No edits are possible: the same list without handles, menus and row action. */
  readOnly?: boolean;
  /** A row other than the current one was pressed (click, tap, Enter); absent while playing is not possible. */
  onPlay?: (position: number) => void;
  /** A move from a position to its wanted final position. The list does not reorder itself. */
  onMove?: (fromPosition: number, toPosition: number) => void;
  /** Remove of a pending item. */
  onRemove?: (position: number) => void;
  /**
   * A gesture starts (`drag`, `menu`) or ends (null): a drag or an open row menu. The parent holds
   * queue updates meanwhile, so nothing moves under the pointer (queue QU-12, live-updates N8).
   * onMove and onRemove arrive while the gesture is still held.
   */
  onGestureChange?: (gesture: 'drag' | 'menu' | null) => void;
  /** Add songs is drawn: the hint that nothing follows points to it (QU-7). */
  hasAddFiles?: boolean;
  /** Rows from which the list is virtualised. */
  virtualizeFrom?: number;
  className?: string;
}

/** The states of a row that decide how it is built. */
const CURRENT = 1;
/** A press plays it. */
const PLAYABLE = 2;

const DEFAULT_VIRTUALIZE_FROM = 60;
const LAYOUT_OPTIONS = { estimatedRowHeight: 56, gap: 4 };

/** Where a dropped row ends up: its wanted final position, given a drop before/after a target. */
export function moveTarget(
  from: number,
  target: number,
  dropPosition: 'before' | 'after' | 'on',
): number {
  const slot = dropPosition === 'before' ? target : target + 1;
  return from < slot ? slot - 1 : slot;
}

/**
 * Ordered file-session queue as one playlist: every item in one list, the current one marked, the
 * others played by pressing them; pending items carry a drag handle and a menu. Only reports what
 * the user asked for; nothing moves until the parent passes the changed items (ADR 0145).
 */
export function QueueList({
  items,
  currentPosition,
  sounds = false,
  skippedPosition,
  isBusy = false,
  readOnly = false,
  onPlay,
  onMove,
  onRemove,
  onGestureChange,
  hasAddFiles = false,
  virtualizeFrom = DEFAULT_VIRTUALIZE_FROM,
  className,
}: QueueListProps) {
  const intl = useIntl();
  const currentState = intl.formatMessage({
    id: 'components.queue.now',
  });
  const total = items.length;
  const upNextCount = useMemo(() => items.filter((item) => item.position > currentPosition).length, [items, currentPosition]);
  const busy = isBusy;

  // A drag in progress keeps the drag hooks on even when the list turns busy (the drop itself starts
  // the edit): disabled hooks never report the drag's end, and the parent would hold its queue for good.
  const [dragging, setDragging] = useState(false);
  const gestureRef = useRef(onGestureChange);
  useEffect(() => {
    gestureRef.current = onGestureChange;
  });
  const draggingRef = useRef(false);
  // A list that goes away during a drag ends the held gesture it reported.
  useEffect(
    () => () => {
      if (draggingRef.current) {
        draggingRef.current = false;
        gestureRef.current?.(null);
      }
    },
    [],
  );

  // The handle or menu button that had focus goes when its row becomes current: the row takes it.
  const rootRef = useRef<HTMLDivElement>(null);
  const controlRow = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (controlRow.current !== currentPosition) return;
    controlRow.current = null;
    const row = rootRef.current?.querySelector<HTMLElement>(`[role="row"][data-key="${currentPosition}"]`);
    const active = document.activeElement;
    if (row && active !== row && (active === document.body || row.contains(active))) row.focus();
  }, [currentPosition]);

  const { dragAndDropHooks } = useDragAndDrop({
    isDisabled: busy && !dragging,
    getItems: (keys) => [...keys].map((key) => ({ 'text/plain': String(key) })),
    getAllowedDropOperations: () => ['move'],
    // A drop keeps the played items and the current one where they are.
    getDropOperation: (target) => {
      if (target.type !== 'item') return 'cancel';
      const key = Number(target.key);
      const allowed =
        (target.dropPosition === 'before' && key > currentPosition) ||
        (target.dropPosition === 'after' && key >= currentPosition);
      return allowed ? 'move' : 'cancel';
    },
    onDragStart: () => {
      draggingRef.current = true;
      setDragging(true);
      onGestureChange?.('drag');
    },
    onDragEnd: () => {
      draggingRef.current = false;
      setDragging(false);
      onGestureChange?.(null);
    },
    onReorder(event) {
      const keys = [...event.keys];
      if (keys.length !== 1) return;
      const from = Number(keys[0]);
      const to = moveTarget(from, Number(event.target.key), event.target.dropPosition);
      if (to !== from) onMove?.(from, to);
    },
    renderDropIndicator: (target) => (
      <DropIndicator target={target} className={styles.dropIndicator}>
        <span className={styles.dropLine} />
      </DropIndicator>
    ),
  });

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== 'Delete' || busy || readOnly) return;
    const row = event.target instanceof HTMLElement ? event.target : null;
    if (!row || row.getAttribute('role') !== 'row') return;
    const position = Number(row.getAttribute('data-key'));
    if (Number.isNaN(position) || position <= currentPosition) return;
    event.preventDefault();
    onRemove?.(position);
  };

  // D-207: every skipped item stays in the list with its own error.
  const skippedOf = (row: QueueListItem) =>
    row.error ?? (row.position === skippedPosition ? intl.formatMessage({ id: 'components.queue.skipped' }) : undefined);
  const labelOf = (row: QueueListItem): string => {
    const current = row.position === currentPosition;
    const upNext = row.position > currentPosition;
    const index = row.position - currentPosition;
    const skippedText = skippedOf(row);
    const fileLabel = (state: string) =>
      intl.formatMessage(
        { id: 'components.queue.fileLabel' },
        { state, name: row.name, position: row.position + 1, total },
      );
    const upNextLabel = () =>
      intl.formatMessage({ id: 'components.queue.rowLabel' }, { name: row.name, position: index, total: upNextCount });
    return current
      ? fileLabel(currentState)
      : upNext
        ? [upNextLabel(), row.error].filter(Boolean).join(', ')
        : skippedText
          ? fileLabel(skippedText)
          : intl.formatMessage(
              { id: 'components.queue.playedLabel' },
              { name: row.name, position: row.position + 1, total },
            );
  };
  /** What a row shows, made only for the rows in the page. */
  const contentOf = (row: QueueListItem) => {
    const current = row.position === currentPosition;
    const upNext = row.position > currentPosition;
    const index = row.position - currentPosition;
    const first = index === 1;
    const last = index === upNextCount;
    const skippedText = skippedOf(row);
    const editable = upNext && !readOnly;
    return (
      <>
        <span className={styles.lead}>
          {readOnly ? null : (
            // The library wants a drag button in every row of a draggable list.
            <span className={styles.control} style={upNext ? undefined : { visibility: 'hidden' }} {...OWN_CONTROL}>
              <RacButton
                slot="drag"
                aria-label={intl.formatMessage({ id: 'components.queue.drag' }, { name: row.name })}
                className={styles.iconButton}
              >
                <GripVerticalIcon size="md" />
              </RacButton>
            </span>
          )}
          {current && sounds ? (
            <span className={styles.mark} aria-hidden="true">
              <LevelMeter className={styles.meter} />
            </span>
          ) : !upNext ? (
            <span className={joinClasses(styles.mark, styles.number)} aria-hidden="true">
              {row.position + 1}
            </span>
          ) : null}
        </span>
        <RowBody cover={row.cover} artist={row.artist} trail={row.trail}>
          <span className={styles.name}>{row.name}</span>
          {skippedText ? (
            <span className={styles.error}>
              <AlertWarningIcon size="sm" aria-hidden="true" />
              <span>{skippedText}</span>
            </span>
          ) : null}
          {current ? <span className={vhStyles.visuallyHidden}>{currentState}</span> : null}
          {upNext ? (
            // The order shows the place (ADR 0119).
            <span className={vhStyles.visuallyHidden}>
              {intl.formatMessage({ id: 'components.queue.place' }, { index, total: upNextCount })}
            </span>
          ) : null}
        </RowBody>
        {editable ? (
          <span className={styles.control} {...OWN_CONTROL}>
            <RowMenu
              label={intl.formatMessage({ id: 'components.queue.actions' }, { name: row.name })}
              triggerProps={{ 'data-queue-actions': true }}
              isDisabled={busy}
              onOpenChange={(open) => onGestureChange?.(open ? 'menu' : null)}
              items={[
                {
                  id: 'up',
                  label: intl.formatMessage({ id: 'components.queue.moveUp' }),
                  description: first ? intl.formatMessage({ id: 'components.queue.alreadyFirst' }) : undefined,
                  isDisabled: first,
                },
                {
                  id: 'down',
                  label: intl.formatMessage({ id: 'components.queue.moveDown' }),
                  description: last ? intl.formatMessage({ id: 'components.queue.alreadyLast' }) : undefined,
                  isDisabled: last,
                },
                {
                  id: 'remove',
                  label: intl.formatMessage({ id: 'common.action.remove' }),
                  icon: <CloseIcon size="sm" aria-hidden="true" />,
                  destructive: true,
                },
              ]}
              onAction={(key) => {
                if (key === 'up') onMove?.(row.position, row.position - 1);
                else if (key === 'down') onMove?.(row.position, row.position + 1);
                else onRemove?.(row.position);
              }}
            />
          </span>
        ) : null}
      </>
    );
  };

  const canPlay = !readOnly && onPlay !== undefined;
  const rowItems = useMemo(
    () => items.map((item) => listRow(item, item.position === currentPosition ? CURRENT : canPlay ? PLAYABLE : 0)),
    [items, currentPosition, canPlay],
  );
  // Another request in flight takes the press away without a new row for each song.
  const play = useLatest((position: number) => {
    if (!busy) onPlay?.(position);
  });
  // GridListItem filters aria-current and has no per-row drag switch.
  const attributesOf = (row: QueueListItem) => ({
    'aria-label': labelOf(row),
    'aria-current': row.position === currentPosition ? ('true' as const) : undefined,
    ...(row.position > currentPosition && !readOnly ? {} : { draggable: false }),
  });

  const rows = (
    <GridList
      // Drag hooks may not come and go on one list.
      key={readOnly ? 'read' : 'edit'}
      aria-label={intl.formatMessage({ id: 'components.queue.list' })}
      className={styles.list}
      // queue.md "Keyboard and screen reader": Tab from a row reaches its handle, then its menu button;
      // arrows still move between rows.
      keyboardNavigationBehavior="tab"
      dragAndDropHooks={readOnly ? undefined : dragAndDropHooks}
      items={rowItems}
      renderEmptyState={() => null}
    >
      {({ item, state }) => (
        <GridListItem
          id={item.position}
          textValue={item.name}
          className={joinClasses(styles.item, state === CURRENT && styles.itemCurrent, state === PLAYABLE && styles.itemPlayable)}
          onAction={state === PLAYABLE ? () => play.current(item.position) : undefined}
          render={(props) => <RowElement {...(props as JSX.IntrinsicElements['div'])} item={item} />}
        >
          <RowContent item={item} />
        </GridListItem>
      )}
    </GridList>
  );

  const virtualized = total >= virtualizeFrom;
  return (
    <RowContents render={contentOf} attributes={attributesOf}>
      <div
        ref={rootRef}
        className={joinClasses(styles.queue, className)}
        aria-busy={busy || undefined}
        onFocus={(event) => {
          const target = event.target as HTMLElement;
          const row = target.closest<HTMLElement>('[role="row"]');
          controlRow.current = row && row !== target ? Number(row.dataset.key) : null;
        }}
        onBlur={(event) => {
          // A removed control blurs to nowhere and is still remembered.
          if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) controlRow.current = null;
        }}
      >
        {/* The Delete key bubbles from the focused row (GridList takes no onKeyDown of its own). */}
        {/* eslint-disable-next-line jsx-a11y/no-static-element-interactions */}
        <div
          className={virtualized ? styles.virtual : undefined}
          data-virtualized={virtualized || undefined}
          onKeyDown={onKeyDown}
        >
          {virtualized ? (
            <Virtualizer layout={ListLayout} layoutOptions={LAYOUT_OPTIONS}>{rows}</Virtualizer>
          ) : (
            rows
          )}
        </div>
        {upNextCount === 0 ? (
          <p className={styles.empty}>
            {intl.formatMessage({
              id: hasAddFiles ? 'components.queue.emptyWithAdd' : 'components.queue.empty',
            })}
          </p>
        ) : null}
      </div>
    </RowContents>
  );
}
