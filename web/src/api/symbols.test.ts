import { describe, expect, it } from 'vitest';
import type { EntitySymbol } from './schemas';
import { ENTITY_SYMBOLS, isEntitySymbol, shownSymbol, suggestSymbol, type SymbolKind } from './symbols';

// [name, kind, expected suggestion]
const CASES: [string, SymbolKind, EntitySymbol | null][] = [
  ['Garden', 'room', 'plant'],
  ['Garten', 'room', 'plant'],
  ['Wintergarten', 'room', 'plant'],
  ['Downstairs', 'speakerGroup', 'stairs_down'],
  ['Keller', 'room', 'stairs_down'],
  ['Upstairs', 'speakerGroup', 'stairs_up'],
  ['Obergeschoss', 'speakerGroup', 'stairs_up'],
  ['Office', 'room', 'desk'],
  ['Büro', 'room', 'desk'],
  ['Buero', 'room', 'desk'],
  ['BÜRO', 'room', 'desk'],
  ['Kitchen', 'room', 'cooking_pot'],
  ['Küche', 'room', 'cooking_pot'],
  ['Kueche', 'room', 'cooking_pot'],
  ['Wohnküche', 'room', 'cooking_pot'],
  ['Living room', 'room', 'sofa'],
  ['Wohnzimmer', 'room', 'sofa'],
  ['Schlafzimmer', 'room', 'bed'],
  ['Master bedroom', 'room', 'bed'],
  ['Gästebad', 'room', 'bath'],
  ['Gaestebad', 'room', 'bath'],
  ['Bad', 'room', 'bath'],
  ['Gäste-WC', 'room', 'bath'],
  ['wc', 'room', 'bath'],
  ['Kinderzimmer', 'room', 'toy_brick'],
  ['Kids room', 'room', 'toy_brick'],
  ['TV room', 'room', 'tv'],
  ['Heimkino', 'room', 'tv'],
  ['Waschküche', 'room', 'washing_machine'],
  ['Esszimmer', 'room', 'dining'],
  ['Partykeller', 'room', 'music'],
  ['Hobbykeller', 'room', 'tools'],
  ['Fitnessraum', 'room', 'dumbbell'],
  ['Garage', 'room', 'car'],
  ['Carport', 'room', 'car'],
  ['Car', 'room', 'car'],
  ['Hausbar', 'room', 'coffee'],
  ['Bar', 'room', 'coffee'],
  ['Terrasse', 'room', 'sun'],
  ['Kaminzimmer', 'room', 'flame'],
  ['Flur', 'room', 'door'],
  ['Bibliothek', 'room', 'book'],
  ['Schwimmbad', 'room', 'waves'],
  // English words keep their ae/oe/ue; German umlauts match in both spellings.
  ['Guest room', 'room', 'bed'],
  ['Guests room', 'room', 'bed'],
  ['Blue lounge', 'room', 'sofa'],
  ['Gäste', 'room', 'bed'],
  // The first word of the name that a rule knows decides.
  ['Wohnzimmer/Essen', 'room', 'sofa'],
  ['Essen & Wohnen', 'room', 'dining'],
  ['Home theater', 'speakerGroup', 'tv'],
  ['Home theatre', 'room', 'tv'],
  ['Home cinema', 'room', 'tv'],
  ['Heimkino', 'speakerGroup', 'tv'],
  ['Wohnbereich', 'room', 'sofa'],
  ['Sitting room', 'room', 'sofa'],
  ['Den', 'room', 'sofa'],
  ['Arbeitsraum', 'room', 'desk'],
  ['En suite', 'room', 'bath'],
  ['Ensuite', 'room', 'bath'],
  ['Powder room', 'room', 'bath'],
  ['Poolhouse', 'room', 'waves'],
  ['Treppe', 'room', 'stairs_up'],
  ['Treppenhaus', 'speakerGroup', 'stairs_up'],
  ['Stairs', 'room', 'stairs_up'],
  ['Staircase', 'room', 'stairs_up'],
  ['Hof', 'room', 'plant'],
  ['Innenhof', 'room', 'plant'],
  ['Courtyard', 'room', 'plant'],
  ['Outside', 'speakerGroup', 'plant'],
  ['Outdoor', 'room', 'plant'],
  ['Draußen', 'speakerGroup', 'plant'],
  ['Außenbereich', 'room', 'plant'],
  ['Everywhere', 'speakerGroup', 'house'],
  ['Ganzes Haus', 'speakerGroup', 'house'],
  // The house is a room's own icon: no suggestion claims it.
  ['Haus', 'room', null],
  // Short words do not match inside unrelated words.
  ['Barbara', 'room', null],
  ['Carla', 'room', null],
  ['Oscar', 'room', null],
  ['Badminton', 'room', null],
  ['Transport', 'room', null],
  ['Atelier 3', 'room', null],
  ['Nachbarzimmer', 'room', null],
  ['Speisekammer', 'room', null],
  ['Bahnhof', 'room', null],
  ['', 'room', null],
];

describe('suggestSymbol', () => {
  // Verifies: DR-ROOM-001, DR-GRP-001
  it.each(CASES)('suggests from the name %j (%s)', (name, kind, expected) => {
    expect(suggestSymbol(name, kind)).toBe(expected);
  });

  // Verifies: DR-ROOM-001, DR-GRP-001
  it('shows the chosen symbol before the suggestion, and knows the 24 contract keys', () => {
    expect(shownSymbol({ name: 'Garden', symbol: 'music' }, 'room')).toBe('music');
    expect(shownSymbol({ name: 'Garden', symbol: null }, 'room')).toBe('plant');
    expect(shownSymbol({ name: 'Garden' }, 'room')).toBe('plant');
    expect(shownSymbol({ name: 'Atelier' }, 'speakerGroup')).toBeNull();
    expect(ENTITY_SYMBOLS).toHaveLength(24);
    expect(new Set(ENTITY_SYMBOLS).size).toBe(24);
    expect(isEntitySymbol('stairs_up')).toBe(true);
    expect(isEntitySymbol('castle')).toBe(false);
    expect(isEntitySymbol('toString')).toBe(false);
  });
});
