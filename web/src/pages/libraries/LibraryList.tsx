import { useIntl } from 'react-intl';
import type { Library } from '../../api';
import { LibraryTile, Link } from '../../components';
import { isPublishableLibrary } from './useUsableLibraries';
import styles from './LibraryBrowserPane.module.css';

export interface LibraryListProps {
  /** The usable and publishable libraries in server order; no client sort (browse-library BL-4). */
  readonly libraries: readonly Library[];
  /** The library that holds what is chosen to play. */
  readonly chosenId?: string | undefined;
  readonly onOpen: (library: Library) => void;
}

type TileState = 'admin.libraries.disabled' | 'admin.libraries.unpublished' | 'libraries.pane.notAvailableNow';

/** The picture, the name and the state of a library. */
function TileContent({ library, mark }: { readonly library: Library; readonly mark: TileState | null }) {
  const intl = useIntl();
  return (
    <>
      <LibraryTile libraryId={library.id} covers={library.newestCovers} symbol={library.symbol} className={styles.libraryTile} />
      <span className={styles.libraryName}>{library.name}</span>
      {mark ? <> <small>{intl.formatMessage({ id: mark })}</small></> : null}
    </>
  );
}

/**
 * The libraries to choose from, each with the covers of its newest albums: name only, no type, path or mount
 * source for readers and administrators alike (FR-AUDIO-013). An unavailable library (administrator projection)
 * stays, off, and says so (FR-AUDIO-015); one that is not published says so and opens (BL-4a).
 */
export function LibraryList({ libraries, chosenId, onOpen }: LibraryListProps) {
  const intl = useIntl();
  return (
    <div role="group" aria-label={intl.formatMessage({ id: 'libraries.pane.listLabel' })} className={styles.libraries}>
      {libraries.map((library) => {
        const isOff = library.availability === 'unavailable';
        const mark = isOff ? 'libraries.pane.notAvailableNow' : isPublishableLibrary(library) ? 'admin.libraries.unpublished' : null;
        return (
          <button
            key={library.id}
            type="button"
            className={styles.library}
            data-library={library.id}
            data-marked={mark ? '' : undefined}
            aria-current={library.id === chosenId || undefined}
            aria-disabled={isOff || undefined}
            onClick={() => {
              if (!isOff) onOpen(library);
            }}
          >
            <TileContent library={library} mark={mark} />
          </button>
        );
      })}
    </div>
  );
}

export interface LibraryLinksProps {
  readonly libraries: readonly Library[];
  readonly href: (id: string) => string;
}

/** The same tiles as links to the pages of the libraries (library-files LF-1a). Every one opens: its page says what is wrong. */
export function LibraryLinks({ libraries, href }: LibraryLinksProps) {
  const intl = useIntl();
  return (
    <nav aria-label={intl.formatMessage({ id: 'libraries.pane.listLabel' })} className={styles.libraries} data-page="">
      {libraries.map((library) => {
        const mark =
          library.enabled === false
            ? 'admin.libraries.disabled'
            : library.availability === 'unavailable'
              ? 'libraries.pane.notAvailableNow'
              : isPublishableLibrary(library)
                ? 'admin.libraries.unpublished'
                : null;
        return (
          <Link key={library.id} href={href(library.id)} className={styles.library} data-marked={mark ? '' : undefined}>
            <TileContent library={library} mark={mark} />
          </Link>
        );
      })}
    </nav>
  );
}
