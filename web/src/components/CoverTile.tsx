import type { ReactNode } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { PlayIcon } from '../icons';
import { CheckIcon } from '../icons/library';
import { CoverImage } from './CoverImage';
import { EntityIcon } from './EntityIcon';
import { IconButton } from './IconButton';
import { LevelMeter } from './LevelMeter';
import { hueOf } from '../theme/hue';
import { hueProps } from '../theme/light/hueProps';
import { joinClasses } from './classNames';
import styles from './CoverTile.module.css';

/** The Play control of a tile or a song row. Leave it out where nothing can be started. */
export interface PlayAction {
  /** Names what starts and where: "Play Jazz in Kitchen". */
  readonly label: string;
  readonly onPress: () => void;
  /** This one is starting. */
  readonly isPending?: boolean;
  /** Cannot start now; it stays focusable, so its reason can be read. */
  readonly isDisabled?: boolean;
  /** The ID of the text with the reason. */
  readonly describedBy?: string;
}

/** A press on what an action belongs to, for example the whole row of a song. */
export function pressPlay(action: PlayAction | undefined): void {
  if (action && !action.isDisabled && !action.isPending) action.onPress();
}

export interface CoverTileProps {
  readonly libraryId: string;
  /** The name of the folder, shown in full. */
  readonly name: string;
  /** The announced cover (FR-AUDIO-021); absent: the folder symbol on its own colour, no request. */
  readonly coverItemId?: string | undefined;
  /** A second line below the name, for example the artist of an album. */
  readonly second?: string | undefined;
  /** In place of the one cover: a picture made of several. */
  readonly art?: ReactNode;
  /** Drawn without a cover, in place of the folder symbol. */
  readonly symbol?: ReactNode;
  /** A person, not a record: the cover is a circle. */
  readonly isRound?: boolean;
  readonly onOpen: () => void;
  readonly play?: PlayAction | undefined;
  /** A menu button beside the name, at most 44 px wide. */
  readonly menu?: ReactNode;
  /** Chosen in a list that chooses. */
  readonly isSelected?: boolean;
  /** Its songs are what plays in the chosen place. */
  readonly isCurrent?: boolean;
  /** Its song is heard now: the mark is drawn. */
  readonly sounds?: boolean;
  /** The tile lies in a grid whose cell opens it too: the opening button is then no second tab stop. */
  readonly isInGrid?: boolean;
  readonly className?: string;
}

/** A folder as a cover: the tile opens it, the round button on the cover starts it (D-244). */
export function CoverTile({
  libraryId,
  name,
  coverItemId,
  second,
  art,
  symbol,
  isRound = false,
  onOpen,
  play,
  menu,
  isSelected = false,
  isCurrent = false,
  sounds = false,
  isInGrid = false,
  className,
}: CoverTileProps) {
  const intl = useIntl();
  const state = isCurrent ? (sounds ? 'current' : 'paused') : isSelected ? 'selected' : 'none';
  return (
    <div
      className={joinClasses(styles.tile, className)}
      data-tile=""
      // By its name, so a folder looks the same on every visit and beside its neighbours.
      {...hueProps(hueOf(name))}
      data-selected={isSelected || undefined}
      data-current={isCurrent || undefined}
      data-round={isRound || undefined}
    >
      <RacButton
        className={styles.open}
        aria-label={intl.formatMessage({ id: 'libraryPlay.tile.open' }, { name: second ? `${name}, ${second}` : name, state })}
        excludeFromTabOrder={isInGrid}
        onPress={onOpen}
      >
        {art ? <span className={styles.cover}>{art}</span> : <CoverImage
          libraryId={libraryId}
          itemId={coverItemId}
          size="large"
          className={styles.cover}
          fallback={<span className={styles.symbol}>{symbol ?? <EntityIcon kind="folder" />}</span>}
        />}
        <span className={styles.name}>
          {isCurrent && sounds ? <LevelMeter className={styles.mark} /> : isSelected && !isCurrent ? <CheckIcon size="sm" className={styles.mark} /> : null}
          {name}
          {second ? <span className={styles.second}>{second}</span> : null}
        </span>
      </RacButton>
      {play ? <PlayDisc action={play} className={styles.play} /> : null}
      {menu ? <span className={styles.menu}>{menu}</span> : null}
    </div>
  );
}

/** The round Play button: 48 px, always there on touch, on hover and focus with a mouse. */
function PlayDisc({ action, className }: { readonly action: PlayAction; readonly className?: string | undefined }) {
  const { label, onPress, isPending = false, isDisabled = false, describedBy } = action;
  return (
    <span className={joinClasses(styles.disc, className)} data-pending={isPending || undefined}>
      <IconButton
        variant="onPaneMain"
        className={styles.discButton}
        aria-label={label}
        aria-describedby={isDisabled ? describedBy : undefined}
        aria-disabled={isDisabled ? true : undefined}
        isPending={isPending}
        onPress={() => {
          if (!isDisabled) onPress();
        }}
      >
        <PlayIcon />
      </IconButton>
    </span>
  );
}
