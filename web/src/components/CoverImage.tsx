import { useState, type ReactNode } from 'react';
import { API_BASE_PATH } from '../api/base';
import type { components } from '../api/generated/app-api';
import { EntityIcon } from './EntityIcon';
import { joinClasses } from './classNames';
import styles from './CoverImage.module.css';

/**
 * Sizes of the cover in px: rows and the playback bar, the file page header, the session view;
 * `large` fills the column up to 20 rem (the playback page).
 */
export type CoverImageSize = 40 | 96 | 128 | 'large';

export interface CoverImageProps {
  /** Library the cover belongs to (`getLibraryCover` path). */
  libraryId?: string;
  /** The announced cover item (`coverItemId` or `file.cover.itemId`). Absent: placeholder, no request. */
  itemId?: string | null | undefined;
  /** A cover that is known by its URL (`sessionCoverUrl`), in place of library and item. */
  url?: string | null;
  size: CoverImageSize;
  /** Text alternative. Empty by default: the cover sits beside a visible name. */
  alt?: string;
  /** Drawn instead of the file icon when there is no artwork (or it fails to load). */
  fallback?: ReactNode;
  className?: string;
}

/** Which picture of a library cover to ask for: the scaled one of the contract (ADR 0130), or the stored one. */
export type CoverPictureSize = components['schemas']['CoverSize'] | 'full';

/** The URL of `getLibraryCover` (the session cookie carries the credentials); small unless the cover is large. */
export function coverUrl(libraryId: string, itemId: string, size: CoverPictureSize = 'small'): string {
  const query = size === 'full' ? '' : `?size=${size}`;
  return `${API_BASE_PATH}/libraries/${encodeURIComponent(libraryId)}/covers/${encodeURIComponent(itemId)}${query}`;
}

/**
 * A square cover (FR-AUDIO-021, ADR 0064): the image of an announced `itemId`, otherwise (or when
 * the image fails to load, without a retry) a neutral icon tile. Never requests an unannounced cover.
 */
export function CoverImage({ libraryId, itemId, url: givenUrl, size, alt = '', fallback, className }: CoverImageProps) {
  const url = givenUrl ?? (libraryId && itemId ? coverUrl(libraryId, itemId) : null);
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const large = size === 'large';
  const box = large ? undefined : { width: size, height: size };
  const label = alt === '' ? { 'aria-hidden': true as const } : { role: 'img' as const, 'aria-label': alt };

  if (url === null || failedUrl === url) {
    return (
      <span
        className={joinClasses(styles.cover, styles.placeholder, large && styles.large, className)}
        style={box}
        data-cover="placeholder"
        {...label}
      >
        {fallback ?? <EntityIcon kind="file" size={size === 40 ? 'md' : 'lg'} />}
      </span>
    );
  }
  return (
    <img
      className={joinClasses(styles.cover, large && styles.large, className)}
      src={url}
      alt={alt}
      {...(large ? {} : { width: size, height: size })}
      loading="lazy"
      decoding="async"
      data-cover="image"
      onError={() => setFailedUrl(url)}
    />
  );
}
