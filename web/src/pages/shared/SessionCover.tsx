import { type ReactNode } from 'react';
import type { PlaybackSession } from '../../api';
import { CoverImage, PlaceHills, sessionCoverUrl } from '../../components';
import { joinClasses } from '../../components/classNames';
import { hueProps, usePlaceFigure, usePlaceHue } from '../../theme';
import styles from './SessionCover.module.css';

export interface SessionCoverProps {
  /** What plays; only `sessionCoverUrl` reads it. */
  readonly session: (Parameters<typeof sessionCoverUrl>[0] & Pick<PlaybackSession, 'origin' | 'source'>) | undefined;
  /** The place it stands for while nothing plays; else the picture is that of where the music was started. */
  readonly placeId?: string | undefined;
  /** Drawn large without a cover, and only without a place: a place shows its hills. */
  readonly symbol?: ReactNode;
  /** The ball of the hills goes from note to note: the music plays and is not paused. */
  readonly moving?: boolean;
  /** Gives the size, `--cover-size`, and where the usual corner does not fit, `--cover-radius`. */
  readonly className?: string | undefined;
  /** The stored picture of a library cover, for the large covers; else the small one. */
  readonly full?: boolean;
}

/**
 * The picture of a place (ADR 0124, ADR 0144): the cover of what it plays, else (or when the image does
 * not load) its figure as hills in its own colour, an empty gray tile until both are known. Only
 * `sessionCoverUrl` decides which, never the kind of source. Decorative.
 */
export function SessionCover({ session, placeId, symbol, moving = false, className, full = false }: SessionCoverProps) {
  const place = session?.origin.id ?? placeId;
  const hue = usePlaceHue(place);
  const figure = usePlaceFigure(place);
  const hills = figure && <PlaceHills figure={figure} moving={moving} />;
  return (
    <span className={joinClasses(styles.art, className)} {...hueProps(hue)} data-session-cover="" data-spotify-cover={session?.source.kind === 'spotify' || undefined} aria-hidden="true">
      <CoverImage
        url={session ? sessionCoverUrl(session, full ? 'full' : 'small') : null}
        size="large"
        className={styles.cover}
        fallback={place ? <>{hills}</> : <span className={styles.symbol}>{symbol}</span>}
      />
    </span>
  );
}
