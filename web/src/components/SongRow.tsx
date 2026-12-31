import type { ReactNode } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { shownTitle } from '../api/entryName';
import { LoaderIcon } from '../icons';
import { CoverImage } from './CoverImage';
import type { PlayAction } from './CoverTile';
import { EntityIcon } from './EntityIcon';
import { LevelMeter } from './LevelMeter';
import type { LibraryEntryItem } from './LibraryBrowser';
import { joinClasses } from './classNames';
import styles from './SongRow.module.css';

/** The height of a row with a title and one line below it: the estimate for a windowed list. */
export const SONG_ROW_HEIGHT = 60;

export interface SongRowProps {
  readonly libraryId: string;
  readonly entry: LibraryEntryItem & { readonly artist?: string | undefined };
  /** Pressing the row plays the song. Absent: the row only shows it. */
  readonly play?: PlayAction | undefined;
  /** In place of the cover, for example the number of a song in its album. */
  readonly art?: ReactNode;
  /** Between the words and the buttons: the album, the length. */
  readonly detail?: ReactNode;
  /** Buttons at the end of the row (a menu). */
  readonly actions?: ReactNode;
  readonly isCurrent?: boolean;
  /** The current song is heard now: its mark is drawn. */
  readonly sounds?: boolean;
  /** The row lies in a grid whose cell plays it too: the button is then no second tab stop. */
  readonly isInGrid?: boolean;
  readonly className?: string;
}

/** One song: its cover, its title (else the file name) and its artist, both in full. */
export function SongRow({ libraryId, entry, play, art, detail, actions, isCurrent = false, sounds = false, isInGrid = false, className }: SongRowProps) {
  const intl = useIntl();
  const unsupported = entry.supported === false;
  const title = shownTitle(entry.title, entry.name);
  const second = unsupported
    ? intl.formatMessage({ id: 'components.library.subUnsupported' }, { kind: intl.formatMessage({ id: 'components.library.kindUnsupported' }) })
    : entry.artist;
  const content = (
    <>
      <span className={styles.art} aria-hidden="true">
        {art !== undefined ? art : unsupported ? <EntityIcon kind="file" size="md" /> : <CoverImage libraryId={libraryId} itemId={entry.coverItemId} size={40} className={styles.cover} />}
      </span>
      <span className={styles.words}>
        <span className={styles.title}>{title}</span>
        {/* The space keeps the two apart where the row is read as one text; the layout drops it. */}
        {second ? <> <span className={styles.second}>{second}</span></> : null}
      </span>
      {detail}
      {play?.isPending ? <LoaderIcon size="sm" className={styles.pending} /> : isCurrent && sounds ? <LevelMeter className={styles.mark} /> : null}
    </>
  );
  return (
    <div className={joinClasses(styles.row, className)} data-current={isCurrent || undefined} data-unsupported={unsupported || undefined}>
      {play && !unsupported ? (
        <RacButton
          className={styles.main}
          aria-label={play.label}
          aria-current={isCurrent || undefined}
          aria-busy={play.isPending || undefined}
          aria-disabled={play.isDisabled || play.isPending ? true : undefined}
          aria-describedby={play.isDisabled ? play.describedBy : undefined}
          excludeFromTabOrder={isInGrid}
          onPress={() => {
            if (!play.isDisabled && !play.isPending) play.onPress();
          }}
        >
          {content}
        </RacButton>
      ) : (
        <div className={styles.main}>{content}</div>
      )}
      {actions ? <span className={styles.actions}>{actions}</span> : null}
    </div>
  );
}
