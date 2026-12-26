import { useIntl } from 'react-intl';
import type { LibrarySort } from '../api';
import { Select } from './Select';

export interface SortSelectProps {
  /** The sort in effect. */
  value: LibrarySort;
  onChange: (value: LibrarySort) => void;
  /** A read is running (components.md "Sort select": disabled while loading). */
  isDisabled?: boolean;
  className?: string;
}

/** Every library sort, in menu order; also the allow-list for stored sorts (playMemory). */
export const LIBRARY_SORTS: readonly LibrarySort[] = ['default', 'name', 'newest'];

/**
 * "Sort by" select with My order, Name and Newest (FR-AUDIO-020; browse-library BL-6a,
 * library-files LF-5a). Controlled; the sort is per viewer and never saved here.
 */
export function SortSelect({ value, onChange, isDisabled = false, className }: SortSelectProps) {
  const intl = useIntl();
  const labels = {
    default: intl.formatMessage({ id: 'components.sort.default' }),
    name: intl.formatMessage({ id: 'components.sort.name' }),
    newest: intl.formatMessage({ id: 'components.sort.newest' }),
  };
  return (
    <Select
      auto
      className={className}
      label={intl.formatMessage({ id: 'components.sort.label' })}
      options={LIBRARY_SORTS.map((id) => ({ id, label: labels[id] }))}
      value={value}
      isDisabled={isDisabled}
      onChange={(next) => onChange(next as LibrarySort)}
    />
  );
}
