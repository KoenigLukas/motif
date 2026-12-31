import { SkeletonBlock, SkeletonList } from '../../components';
import styles from './LibraryFiles.module.css';

const TILES = [0, 1, 2, 3, 4, 5, 6, 7] as const;

/** A folder on its way: covers of empty glass where the tiles will stand. After 10 s it offers Retry. */
export function LoadingTiles({ statusText, onRetry }: { readonly statusText: string; readonly onRetry?: (() => void) | undefined }) {
  return (
    <div className={styles.loading}>
      <SkeletonList rows={0} statusText={statusText} {...(onRetry ? { onRetry } : {})} />
      <div className={styles.loadingTiles} aria-hidden="true">
        {TILES.map((tile) => (
          <span key={tile} className={styles.loadingTile}>
            <SkeletonBlock ball={{ at: tile, of: TILES.length }} className={styles.loadingCover} />
            <SkeletonBlock width={tile % 3 === 0 ? 'medium' : 'long'} />
          </span>
        ))}
      </div>
    </div>
  );
}
