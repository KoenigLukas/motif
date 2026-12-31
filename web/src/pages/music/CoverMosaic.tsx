import type { ReactNode } from 'react';
import type { MusicCover } from '../../api';
import { CoverImage } from '../../components';
import styles from './Music.module.css';

export interface CoverMosaicProps {
  readonly covers: readonly MusicCover[];
  /** Drawn without a cover. */
  readonly symbol: ReactNode;
}

/** The covers of several albums as one picture: four in a square, or one alone. */
export function CoverMosaic({ covers, symbol }: CoverMosaicProps) {
  const shown = covers.length >= 4 ? covers.slice(0, 4) : covers.slice(0, 1);
  return (
    <span className={styles.mosaic} data-count={shown.length} aria-hidden="true">
      {shown.length === 0
        ? symbol
        : shown.map(({ libraryId, itemId }) => <CoverImage key={`${libraryId}|${itemId}`} libraryId={libraryId} itemId={itemId} size="large" />)}
    </span>
  );
}
