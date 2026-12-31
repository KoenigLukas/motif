import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import { FilterField } from '../../components';

export interface LibrarySearchProps {
  readonly value: string;
  readonly onChange: (value: string) => void;
  /** The search was begun on another page of the Library and is still being written. */
  readonly goesOn?: boolean;
}

/** The search of the Library, in its head. */
export function LibrarySearch({ value, onChange, goesOn = false }: LibrarySearchProps) {
  const intl = useIntl();
  return (
    <FilterField
      label={intl.formatMessage({ id: 'music.search' })}
      value={value}
      onChange={onChange}
      // eslint-disable-next-line jsx-a11y/no-autofocus -- the reader is typing in it already
      autoFocus={goesOn}
    />
  );
}

/** The same search on the folders: what is typed goes on where the results are. */
export function FolderPageSearch() {
  const navigate = useNavigate();
  return <LibrarySearch value="" onChange={(words) => words !== '' && void navigate(`/music?q=${encodeURIComponent(words)}`, { state: { goesOn: true } })} />;
}
