import { forwardRef, type ReactElement, type ReactNode } from 'react';
import { Heading } from 'react-aria-components';
import { renderPrimaryAction, type PrimaryAction } from './actionTypes';
import { joinClasses } from './classNames';
import { EntityIcon } from './EntityIcon';
import { Orb, type OrbState } from './Orb';
import styles from './StateScene.module.css';

/** The three symbols on the tilted tiles; the middle one stands in front. */
export type SceneTiles = readonly [ReactNode, ReactNode, ReactNode];

const room = (symbol: 'sofa' | 'cooking_pot' | 'bed') => <EntityIcon kind="room" entity={{ name: '', symbol }} />;
/** The rooms of a house: the scene of a home that is still empty. */
const ROOM_TILES: SceneTiles = [room('sofa'), room('cooking_pot'), room('bed')];

export interface StateSceneProps {
  /** `tiles`: nothing here yet. `orb`: the ball of the house, for a page that is not there or not ready. */
  readonly art: 'tiles' | 'orb';
  readonly tiles?: SceneTiles;
  readonly orb?: OrbState;
  readonly title: string;
  readonly text?: ReactNode;
  readonly action?: PrimaryAction | ReactElement;
  /** 1 where the scene is the page, 2 below a page heading. */
  readonly level?: 1 | 2;
  /** `page` stands in the middle of the page. `pane` is the small form inside a pane, without its picture. */
  readonly size?: 'page' | 'pane';
  readonly headingId?: string;
  readonly className?: string;
  /** More below the text, for example technical details. */
  readonly children?: ReactNode;
}

/** An empty, missing or waiting page as a picture with a title and one thing to do. The heading can take the focus. */
export const StateScene = forwardRef<HTMLHeadingElement, StateSceneProps>(function StateScene(
  { art, tiles = ROOM_TILES, orb = 'gone', title, text, action, level = 2, size = 'page', headingId, className, children },
  ref,
) {
  const renderedAction = renderPrimaryAction(action);
  return (
    <div className={joinClasses(styles.scene, className)} data-size={size}>
      {art === 'orb' ? <Orb state={orb} className={styles.orb} /> : null}
      {art === 'tiles' && size === 'page' ? (
        <span className={styles.tiles} aria-hidden="true">
          {tiles.map((tile, index) => <span key={index}>{tile}</span>)}
        </span>
      ) : null}
      <Heading ref={ref} level={level} tabIndex={-1} id={headingId} className={styles.title}>
        {title}
      </Heading>
      {text ? <p className={styles.text}>{text}</p> : null}
      {children}
      {renderedAction}
    </div>
  );
});
