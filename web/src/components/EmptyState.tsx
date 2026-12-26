import { isValidElement, type ReactElement, type ReactNode } from 'react';
import type { PrimaryAction } from './actionTypes';
import { EntityIcon, type EntityIconProps } from './EntityIcon';
import { StateScene, type SceneTiles } from './StateScene';

export interface EmptyStateProps {
  title: string;
  body?: string;
  /** What is missing here; it stands on the tile in front. Without one the state is the small form for a pane. */
  icon?: ReactNode;
  action?: PrimaryAction | ReactElement;
  className?: string;
}

const music = <EntityIcon kind="room" entity={{ name: '', symbol: 'music' }} />;

/** The two things beside the missing one. A room needs none: its scene shows three rooms. */
function tilesAround(icon: ReactNode): SceneTiles | undefined {
  const kind = isValidElement<EntityIconProps>(icon) && icon.type === EntityIcon ? icon.props.kind : null;
  switch (kind) {
    case 'room':
    case 'speakerGroup':
      return undefined;
    case 'user':
      return [<EntityIcon kind="user" />, <EntityIcon kind="userGroup" />, <EntityIcon kind="user" />];
    case 'userGroup':
      return [<EntityIcon kind="user" />, icon, <EntityIcon kind="user" />];
    case 'library':
    case 'folder':
      return [music, icon, <EntityIcon kind="file" />];
    default:
      return [music, icon, <EntityIcon kind="room" />];
  }
}

/** Nothing here yet (or nothing found), with the one thing to do about it: a `StateScene` below the page heading. */
export function EmptyState({ title, body, icon, action, className }: EmptyStateProps) {
  return (
    <StateScene
      art="tiles"
      tiles={tilesAround(icon)}
      size={icon ? 'page' : 'pane'}
      title={title}
      text={body}
      action={action}
      className={className}
    />
  );
}
