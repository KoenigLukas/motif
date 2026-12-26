import { useMemo, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { Checkbox, CheckboxGroup } from './Checkbox';
import { EntityIcon, type EntityKind } from './EntityIcon';
import { SearchField } from './SearchField';
import styles from './MemberPicker.module.css';

export interface MemberPickerItem {
  id: string;
  name: string;
  /** The entity the row stands for; its icon leads the name (FEAT-105, "Entity icons" in components.md). */
  kind?: EntityKind;
  /** Secondary line under the name, for example "Now in room Hall. Adding moves it to Patio." */
  secondary?: string;
  /** Badge slot, for example a connection badge or the "Administrator" badge. */
  badge?: ReactNode;
  /** Extra text the local search also matches (for example the description). */
  searchText?: string;
  /** When set the row is disabled and shows this reason as text. */
  disabledReason?: string;
}

export interface MemberPickerProps {
  /** Visible label of the checkbox group, for example "Speakers". */
  label: string;
  /** Visible label of the search field, for example "Search speakers". */
  searchLabel: string;
  clearLabel?: string;
  items: readonly MemberPickerItem[];
  selectedIds: readonly string[];
  onChange: (ids: string[]) => void;
  /** Text shown when the list has no items at all, for example "No other speakers that you can manage." */
  emptyText: string;
  /** Status text for a search without a match; default: No match for "query". */
  noMatchText?: (query: string) => string;
  /** Polite status of the selection; default: "N selected." */
  selectedText?: (count: number) => string;
  isDisabled?: boolean;
  className?: string;
}

/**
 * Body of the "Add speakers" / "Add members" dialog or sheet: a local search field above a labelled
 * checkbox list (not a ComboBox; design Q2). Selections persist while the search narrows the list.
 * The dialog around it, the data loading and the submit button belong to the screen.
 */
export function MemberPicker({
  label,
  searchLabel,
  clearLabel,
  items,
  selectedIds,
  onChange,
  emptyText,
  noMatchText,
  selectedText,
  isDisabled = false,
  className,
}: MemberPickerProps) {
  const intl = useIntl();
  const [query, setQuery] = useState('');
  const normalized = query.trim().toLowerCase();
  const visible = useMemo(
    () =>
      normalized === ''
        ? items
        : items.filter((item) =>
            `${item.name} ${item.searchText ?? ''}`.toLowerCase().includes(normalized),
          ),
    [items, normalized],
  );
  const noMatch = items.length > 0 && visible.length === 0;

  return (
    <div className={className ? `${styles.picker} ${className}` : styles.picker}>
      {items.length === 0 ? (
        <p className={styles.empty}>{emptyText}</p>
      ) : (
        <>
          <SearchField
            label={searchLabel}
            clearLabel={clearLabel}
            value={query}
            onChange={setQuery}
            status={
              noMatch
                ? (noMatchText?.(query.trim()) ??
                  intl.formatMessage({ id: 'components.memberPicker.noMatch' }, { query: query.trim() }))
                : undefined
            }
          />
          <CheckboxGroup
            label={label}
            value={[...selectedIds]}
            onChange={onChange}
            isDisabled={isDisabled}
          >
            <div className={styles.list}>
              {visible.map((item) => (
                <Checkbox
                  key={item.id}
                  value={item.id}
                  isDisabled={item.disabledReason !== undefined}
                  className={styles.item}
                >
                  <span className={styles.text}>
                    {item.kind ? (
                      <span className={styles.nameLine}>
                        <EntityIcon kind={item.kind} size="md" />
                        <span className={styles.name}>{item.name}</span>
                      </span>
                    ) : (
                      <span className={styles.name}>{item.name}</span>
                    )}
                    {item.secondary ? <span className={styles.note}>{item.secondary}</span> : null}
                    {item.badge ? <span className={styles.badge}>{item.badge}</span> : null}
                    {item.disabledReason ? (
                      <span className={styles.reason}>{item.disabledReason}</span>
                    ) : null}
                  </span>
                </Checkbox>
              ))}
            </div>
          </CheckboxGroup>
        </>
      )}
      <p role="status" className={styles.count}>
        {items.length > 0
          ? (selectedText?.(selectedIds.length) ??
            intl.formatMessage({ id: 'components.memberPicker.selected' }, { count: selectedIds.length }))
          : ''}
      </p>
    </div>
  );
}
