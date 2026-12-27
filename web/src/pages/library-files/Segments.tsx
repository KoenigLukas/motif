import { useIntl } from 'react-intl';
import type { Library, LibrarySort } from '../../api';
import { EntityIcon, LIBRARY_SORTS, SegmentLinks, Segments } from '../../components';
import { ReadOnlyMark } from './ReadOnlyMark';

/** The page with all libraries as tiles (LF-1a), in the sort chosen here. */
export const allLibrariesHref = (sortQuery = '') => `/libraries?view=all${sortQuery ? `&${sortQuery}` : ''}`;

export interface LibrarySwitchProps {
  /** The libraries this user may use. */
  readonly libraries: readonly Library[];
  readonly currentId: string;
  readonly href: (id: string) => string;
  /** The open library takes no files, and this user manages it. */
  readonly isReadOnly?: boolean;
}

/** The libraries of the house as segments; with a single one there is nothing to choose. */
export function LibrarySwitch({ libraries, currentId, href, isReadOnly = false }: LibrarySwitchProps) {
  const intl = useIntl();
  if (libraries.length < 2) return null;
  return (
    <SegmentLinks
      label={intl.formatMessage({ id: 'libraries.pane.listLabel' })}
      items={libraries.map(({ id, name, symbol }) => ({
        href: href(id),
        label: (
          <>
            {symbol ? <EntityIcon kind="library" entity={{ name, symbol }} size="sm" /> : null}
            {name}
            {isReadOnly && id === currentId ? <ReadOnlyMark /> : null}
          </>
        ),
        isCurrent: id === currentId,
      }))}
    />
  );
}

export interface SortSwitchProps {
  readonly value: LibrarySort;
  readonly onChange: (sort: LibrarySort) => void;
}

/** "My order, Name, Newest" (LF-5a): for this reader only, never saved on the server. */
export function SortSwitch({ value, onChange }: SortSwitchProps) {
  const intl = useIntl();
  return (
    <Segments
      label={intl.formatMessage({ id: 'components.sort.label' })}
      value={value}
      onChange={onChange}
      options={LIBRARY_SORTS.map((sort) => ({ value: sort, label: intl.formatMessage({ id: `components.sort.${sort}` }) }))}
    />
  );
}
