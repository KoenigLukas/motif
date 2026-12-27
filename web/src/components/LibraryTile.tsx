import { useMemo, useState, type CSSProperties } from 'react';
import type { EntitySymbol } from '../api';
import { hueProps } from '../theme';
import { fnv1a, HUES, hueOf } from '../theme/hue';
import { joinClasses } from './classNames';
import { coverUrl } from './CoverImage';
import { EntityIcon } from './EntityIcon';
import styles from './LibraryTile.module.css';

const SPINES = 5;
/** The covers the tile has room for; further ones are not loaded. */
const COVERS = 3;

/** Which covers have loaded or failed for the list `key`, and the ones the tile shows. */
interface Loads {
  readonly key: string;
  readonly loaded: readonly string[];
  readonly failed: readonly string[];
  readonly shown: readonly string[];
}

/** The shown covers change only once every wanted one has loaded or failed. */
function resolve(loads: Loads, wanted: readonly string[]): Loads {
  const pending = wanted.some((url) => !loads.loaded.includes(url) && !loads.failed.includes(url));
  return pending ? loads : { ...loads, shown: wanted.filter((url) => loads.loaded.includes(url)) };
}

/**
 * The pictures of the tile, newest first. A new list is tried anew, the failed ones included, and the old covers
 * stay until it is there.
 */
function useCovers(wanted: readonly string[]) {
  const key = wanted.join(' ');
  const [state, setState] = useState<Loads>({ key: '', loaded: [], failed: [], shown: [] });
  let loads = state;
  if (loads.key !== key) {
    const loaded = state.loaded.filter((url) => state.shown.includes(url) || wanted.includes(url));
    loads = resolve({ key, loaded, failed: [], shown: state.shown }, wanted);
    setState(loads);
  }
  const settle = (url: string, result: 'loaded' | 'failed') =>
    setState((current) => resolve({ ...current, [result]: [...current[result], url] }, wanted));
  const waiting = wanted.filter((url) => !loads.shown.includes(url) && !loads.failed.includes(url));
  return { shown: loads.shown, waiting, settle };
}

export interface LibraryTileProps {
  readonly libraryId: string;
  /** `Library.newestCovers`: the cover items of the newest albums, newest first. */
  readonly covers?: readonly string[] | undefined;
  /** The symbol an administrator chose (D-269): it stands on the tile in place of covers and records. */
  readonly symbol?: EntitySymbol | null | undefined;
  readonly className?: string;
}

/**
 * The cabinet that leads a library's row (ADR 0119): up to three covers of its newest albums
 * (FR-AUDIO-021), and until one has loaded a few records drawn from its ID, so the same library always has the
 * same ones. Decorative.
 */
export function LibraryTile({ symbol, ...props }: LibraryTileProps) {
  return symbol ? (
    <span className={joinClasses(styles.tile, props.className)} aria-hidden="true" data-chosen="" {...hueProps(hueOf(props.libraryId))}>
      <EntityIcon kind="library" entity={{ name: '', symbol }} className={styles.symbol} />
    </span>
  ) : (
    <Records {...props} />
  );
}

function Records({ libraryId, covers = [], className }: Omit<LibraryTileProps, 'symbol'>) {
  const { shown, waiting, settle } = useCovers(covers.slice(0, COVERS).map((itemId) => coverUrl(libraryId, itemId)));
  const spines = useMemo(
    () =>
      Array.from({ length: SPINES }, (_, index) => {
        const own = fnv1a(`${libraryId}:${index}`);
        return { hue: HUES[own % HUES.length], width: 8 + ((own >>> 4) % 10), height: 76 + ((own >>> 9) % 20), band: (own >>> 14) % 3 };
      }),
    [libraryId],
  );
  return (
    <span className={joinClasses(styles.tile, className)} aria-hidden="true" data-covered={shown.length > 0 ? '' : undefined}>
      <span className={styles.records}>
        <span className={styles.shelf}>
          {spines.map((spine, index) => (
            <span
              key={index}
              className={styles.spine}
              data-band={spine.band}
              style={{ '--spine-hue': spine.hue, '--spine-width': `${spine.width}px`, '--spine-height': `${spine.height}%` } as CSSProperties}
            />
          ))}
        </span>
      </span>
      {/* The arrangement: the styles place each shown cover by the count and its place. Loading ones are unseen. */}
      <span className={styles.covers} data-count={shown.length}>
        {[...shown, ...waiting].map((url) => {
          const place = shown.indexOf(url);
          return (
            <img
              key={url}
              className={place < 0 ? styles.loading : styles.cover}
              src={url}
              alt=""
              data-place={place < 0 ? undefined : place}
              style={place < 0 ? undefined : ({ '--place': place } as CSSProperties)}
              onLoad={() => settle(url, 'loaded')}
              onError={() => settle(url, 'failed')}
            />
          );
        })}
      </span>
    </span>
  );
}
