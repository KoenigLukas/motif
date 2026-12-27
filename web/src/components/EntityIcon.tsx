import type { ComponentType } from 'react';
import { shownSymbol, type EntitySymbol, type SymbolBearer } from '../api';
import {
  BathIcon,
  BedIcon,
  BluetoothIcon,
  BookIcon,
  CarIcon,
  CoffeeIcon,
  CookingPotIcon,
  DeskIcon,
  DiningIcon,
  DoorIcon,
  DumbbellIcon,
  FlameIcon,
  GamepadIcon,
  MusicIcon,
  PlantIcon,
  SofaIcon,
  StairsDownIcon,
  StairsUpIcon,
  SunIcon,
  ToolsIcon,
  ToyBrickIcon,
  TvIcon,
  WashingMachineIcon,
  WavesIcon,
  CirclePlayIcon,
  FileAudioIcon,
  FolderIcon,
  LibraryIcon,
  RoomIcon,
  SpeakerGroupIcon,
  SpeakerIcon,
  UserIcon,
  UsersIcon,
  type NamedIconProps,
} from '../icons';
import { SpeakerCabinet } from './SpeakerCabinet';

/**
 * The kinds of thing the interface shows, each with one icon (FEAT-105, web/design/components.md "Entity icons");
 * a given room or speaker group wears its symbol instead (ADR 0118).
 */
export type EntityKind =
  | 'speaker'
  | 'speakerGroup'
  | 'room'
  | 'user'
  | 'userGroup'
  | 'library'
  | 'folder'
  | 'file'
  | 'bluetooth'
  | 'fileSource'
  | 'session';

const ENTITY_ICONS: Record<EntityKind, ComponentType<NamedIconProps>> = {
  speaker: SpeakerIcon,
  speakerGroup: SpeakerGroupIcon,
  room: RoomIcon,
  user: UserIcon,
  userGroup: UsersIcon,
  library: LibraryIcon,
  folder: FolderIcon,
  file: FileAudioIcon,
  bluetooth: BluetoothIcon,
  fileSource: FileAudioIcon,
  session: CirclePlayIcon,
};

// The drawing of each symbol a room or speaker group may wear (ADR 0118); a new contract key without one fails the type check.
const SYMBOL_ICONS: Record<EntitySymbol, ComponentType<NamedIconProps>> = {
  house: RoomIcon,
  sofa: SofaIcon,
  bed: BedIcon,
  cooking_pot: CookingPotIcon,
  dining: DiningIcon,
  bath: BathIcon,
  desk: DeskIcon,
  plant: PlantIcon,
  sun: SunIcon,
  stairs_down: StairsDownIcon,
  stairs_up: StairsUpIcon,
  car: CarIcon,
  tools: ToolsIcon,
  dumbbell: DumbbellIcon,
  book: BookIcon,
  tv: TvIcon,
  gamepad: GamepadIcon,
  toy_brick: ToyBrickIcon,
  washing_machine: WashingMachineIcon,
  door: DoorIcon,
  flame: FlameIcon,
  waves: WavesIcon,
  coffee: CoffeeIcon,
  music: MusicIcon,
};

export interface EntityIconProps extends NamedIconProps {
  kind: EntityKind;
  /**
   * The given room, speaker group or library (ADR 0118, D-269): its chosen symbol, else the one suggested by
   * its name (not for a library), else the kind's own icon. Leave it out for a section (navigation, a list's heading, an
   * empty state, a rights category), which keeps the house and the layers.
   */
  entity?: SymbolBearer | undefined;
  /**
   * Draw the outline glyph of the kind's section (the navigation tab, an area tile) instead of the
   * entity. Only the speaker differs: as an entity it is the drawn cabinet (FEAT-111, rule R2).
   */
  section?: boolean;
}

/**
 * The one place that picks the icon of an entity kind (FEAT-105). Decorative like every Icon unless
 * the call site passes a label (the speaker cabinet is always decorative); web/eslint.config.js refuses direct imports of these icons elsewhere.
 */
export function EntityIcon({ kind, section = false, entity, ...props }: EntityIconProps) {
  if (kind === 'speaker' && !section) {
    return <SpeakerCabinet size={props.size} className={props.className} />;
  }
  // The name of a library suggests nothing: without a chosen symbol it shows its records.
  const symbol =
    entity === undefined ? null : kind === 'library' ? (entity.symbol ?? null) : kind === 'room' || kind === 'speakerGroup' ? shownSymbol(entity, kind) : null;
  if (symbol) {
    const Drawn = SYMBOL_ICONS[symbol];
    return <Drawn data-entity={kind} data-symbol={symbol} {...props} />;
  }
  const Glyph = ENTITY_ICONS[kind];
  return <Glyph data-entity={kind} {...props} />;
}
