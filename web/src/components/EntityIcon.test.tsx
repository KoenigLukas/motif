import { cleanup, render } from '@testing-library/react';
import { ESLint } from 'eslint';
import type { ComponentType } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  BluetoothIcon,
  CookingPotIcon,
  PlantIcon,
  StairsDownIcon,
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
import { EntityIcon, type EntityKind } from './EntityIcon';

// The design map of web/design/components.md "Entity icons" (FEAT-105). A speaker is the drawn
// cabinet (FEAT-111); its outline glyph is only the section icon.
const MAP: Record<Exclude<EntityKind, 'speaker'>, ComponentType<NamedIconProps>> = {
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

describe('EntityIcon', () => {
  afterEach(() => {
    cleanup();
  });

  // Verifies: NFR-APP-002, FR-APP-002
  it('draws the one icon of each entity kind and keeps the size and decorative default', () => {
    const cabinet = render(<EntityIcon kind="speaker" size="lg" className="lead" />).container.firstElementChild;
    expect(cabinet).toHaveAttribute('data-speaker-cabinet');
    expect(cabinet).toHaveAttribute('data-entity', 'speaker');
    expect(cabinet).toHaveAttribute('aria-hidden', 'true');
    expect(cabinet?.getAttribute('class')).toContain('lead');
    cleanup();
    const section = render(<EntityIcon kind="speaker" section size="sm" />).container.querySelector('svg');
    const glyph = render(<SpeakerIcon size="sm" />).container.querySelector('svg');
    expect(section?.innerHTML).toBe(glyph?.innerHTML);
    cleanup();
    for (const [kind, Named] of Object.entries(MAP) as [EntityKind, ComponentType<NamedIconProps>][]) {
      const entity = render(<EntityIcon kind={kind} size="sm" className="lead" />).container.querySelector('svg');
      const named = render(<Named size="sm" className="lead" />).container.querySelector('svg');
      expect(entity, kind).toHaveAttribute('data-entity', kind);
      expect(entity?.getAttribute('data-icon'), kind).toBe(named?.getAttribute('data-icon'));
      expect(entity?.innerHTML, kind).toBe(named?.innerHTML);
      expect(entity, kind).toHaveAttribute('width', '16');
      expect(entity, kind).toHaveAttribute('aria-hidden', 'true');
      expect(entity?.getAttribute('class'), kind).toContain('lead');
      cleanup();
    }
    expect(new Set([SpeakerIcon, ...Object.values(MAP)].filter((icon) => icon !== FileAudioIcon)).size).toBe(
      Object.keys(MAP).length - 1,
    );
  });

  // Verifies: DR-ROOM-001, DR-GRP-001, NFR-APP-002 (a given room, group or library shows its chosen symbol, else the suggestion, else the kind's icon; a section keeps the kind's icon)
  it('draws the symbol of a given room, group or library and keeps the icon of the kind for sections', () => {
    const svg = (ui: Parameters<typeof render>[0]) => {
      const drawn = render(ui).container.querySelector('svg');
      const html = drawn?.innerHTML;
      const attrs = { symbol: drawn?.getAttribute('data-symbol'), entity: drawn?.getAttribute('data-entity') };
      cleanup();
      return { html, ...attrs };
    };
    const html = (Named: ComponentType<NamedIconProps>) => svg(<Named />).html;
    expect(svg(<EntityIcon kind="room" entity={{ name: 'Kitchen', symbol: 'stairs_down' }} />)).toEqual({
      html: html(StairsDownIcon),
      symbol: 'stairs_down',
      entity: 'room',
    });
    expect(svg(<EntityIcon kind="room" entity={{ name: 'Küche', symbol: null }} />).html).toBe(html(CookingPotIcon));
    expect(svg(<EntityIcon kind="speakerGroup" entity={{ name: 'Garden' }} />).html).toBe(html(PlantIcon));
    expect(svg(<EntityIcon kind="room" entity={{ name: 'Atelier' }} />)).toMatchObject({ html: html(RoomIcon), symbol: null });
    expect(svg(<EntityIcon kind="speakerGroup" entity={{ name: 'Evening' }} />).html).toBe(html(SpeakerGroupIcon));
    expect(svg(<EntityIcon kind="room" />).html).toBe(html(RoomIcon));
    expect(svg(<EntityIcon kind="library" entity={{ name: 'Classical', symbol: 'plant' }} />).html).toBe(html(PlantIcon));
    // No symbol is suggested for a library from its name.
    expect(svg(<EntityIcon kind="library" entity={{ name: 'Garden', symbol: null }} />).html).toBe(html(LibraryIcon));
    expect(svg(<EntityIcon kind="library" />).html).toBe(html(LibraryIcon));
  });

  // Verifies: NFR-APP-002
  it('is the only module the lint rule lets import an entity icon', async () => {
    // Vitest runs from web/, so the linter loads web/eslint.config.js.
    const eslint = new ESLint();
    const lint = async (code: string, filePath: string) =>
      (await eslint.lintText(code, { filePath }))[0]?.messages.filter((m) => m.ruleId === 'no-restricted-imports') ?? [];

    const direct = await lint("import { SpeakerIcon } from '../../icons';\nexport const a = SpeakerIcon;\n", 'src/pages/rooms/Fixture.tsx');
    expect(direct).toHaveLength(1);
    expect(direct[0]?.message).toContain('Use <EntityIcon kind=');

    const reexport = await lint("export { LibraryIcon } from '../icons/library';\n", 'src/components/index.ts');
    expect(reexport).toHaveLength(1);

    const symbol = await lint("import { PlantIcon } from '../../icons';\nexport const a = PlantIcon;\n", 'src/pages/rooms/Fixture.tsx');
    expect(symbol).toHaveLength(1);
    expect(symbol[0]?.message).toContain('entity={');

    const own = await lint("import { SpeakerIcon } from '../icons';\nexport const a = SpeakerIcon;\n", 'src/components/EntityIcon.tsx');
    expect(own).toHaveLength(0);
  });
});
