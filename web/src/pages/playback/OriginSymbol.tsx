import type { PlaybackSession } from '../../api';
import { EntityIcon, type EntityIconProps } from '../../components';
import { useOriginEntity } from '../../theme';

export interface OriginSymbolProps extends Omit<EntityIconProps, 'kind' | 'entity' | 'section' | 'origin' | 'name'> {
  readonly origin: PlaybackSession['origin'];
  /** The origin's name as the session gives it (`originName`): the suggestion until the room and group lists are known. */
  readonly name: string;
}

/**
 * A session origin's icon (ADR 0118): a room's or group's chosen symbol from the loaded room and
 * group lists, else the one its name suggests, else the house or the layers; a speaker's session
 * shows the speaker cabinet. Decorative; no request of its own.
 */
export function OriginSymbol({ origin, name, ...props }: OriginSymbolProps) {
  const entity = useOriginEntity(origin, name);
  const kind = origin.kind === 'room' || origin.kind === 'speakerGroup' ? origin.kind : 'speaker';
  return <EntityIcon kind={kind} entity={entity} {...props} />;
}
