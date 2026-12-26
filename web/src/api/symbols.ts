import type { EntitySymbol } from './schemas';

/** The kinds of thing that wear a symbol (ADR 0118). */
export type SymbolKind = 'room' | 'speakerGroup';

/** A room or speaker group as far as its symbol goes: a response's `symbol` may be absent, which means null. */
export interface SymbolBearer {
  readonly name: string;
  readonly symbol?: EntitySymbol | null | undefined;
}

// Every key of the contract's EntitySymbol, in the picker's order: a new key fails the type check here.
const SYMBOL_ORDER: Record<EntitySymbol, true> = {
  house: true,
  sofa: true,
  bed: true,
  cooking_pot: true,
  dining: true,
  bath: true,
  desk: true,
  plant: true,
  sun: true,
  stairs_down: true,
  stairs_up: true,
  car: true,
  tools: true,
  dumbbell: true,
  book: true,
  tv: true,
  gamepad: true,
  toy_brick: true,
  washing_machine: true,
  door: true,
  flame: true,
  waves: true,
  coffee: true,
  music: true,
};

/** The 24 symbols of the contract (`EntitySymbol`), in the picker's order. */
export const ENTITY_SYMBOLS = Object.keys(SYMBOL_ORDER) as readonly EntitySymbol[];

/** Whether a value is one of the contract's symbols. */
export function isEntitySymbol(value: unknown): value is EntitySymbol {
  return typeof value === 'string' && Object.hasOwn(SYMBOL_ORDER, value);
}

/**
 * How a word list entry matches one word of the name:
 * - `word`: the whole word (short words such as "bad", "tv", "car" that would match inside unrelated words);
 * - `alone`: the whole name, one word ("Gäste" is a guest room, "Gäste-WC" a toilet);
 * - `end`: the whole word or the end of a German compound ("Gästebad", "Gäste-WC");
 * - `start`: the start of a word ("Sportraum", "Lesezimmer");
 * - `part`: anywhere in a word, for compounds ("Schlafzimmer", "Wohnküche");
 * an entry with a space matches those words in a row ("living room").
 */
interface Rule {
  readonly symbol: EntitySymbol;
  readonly word?: readonly string[];
  readonly alone?: readonly string[];
  readonly end?: readonly string[];
  readonly start?: readonly string[];
  readonly part?: readonly string[];
  /** Only for this kind (the house is a room's default anyway). */
  readonly only?: SymbolKind;
}

// English and German words in lower case without accents; a German word with an umlaut is written
// folded ("kuche" stands for "Küche" and "Kueche"). The first word of the name that any rule knows
// decides ("Wohnzimmer/Essen" is the living room); within that word the first rule wins, so an
// activity beats a place ("Partykeller" is music, "Gästebad" a bath).
const RULES: readonly Rule[] = [
  {
    symbol: 'waves',
    word: ['spa', 'lake', 'beach', 'ocean', 'see', 'meer', 'strand'],
    end: ['pool'],
    part: ['swimming', 'schwimm', 'sauna', 'whirlpool', 'wellness', 'poolhouse', 'poolhaus'],
  },
  {
    symbol: 'bath',
    word: ['bath', 'baths', 'loo', 'klo', 'shower', 'restroom', 'bader', 'en suite', 'powder room'],
    end: ['bad', 'wc', 'bathroom', 'toilet', 'toilette', 'dusche', 'washroom'],
    start: ['bade'],
    part: ['bathroom', 'toilet', 'washroom', 'badezimmer', 'duschbad', 'ensuite', 'powderroom'],
  },
  {
    symbol: 'washing_machine',
    word: ['laundry', 'hwr', 'utility'],
    part: ['laundry', 'wasch', 'hauswirtschaft', 'bugel'],
  },
  {
    symbol: 'cooking_pot',
    word: ['cuisine'],
    start: ['koch'],
    part: ['kitchen', 'kuche'],
  },
  {
    symbol: 'dining',
    word: ['essen', 'dinner'],
    part: ['dining', 'esszimmer', 'essbereich', 'essecke', 'esstisch', 'speisezimmer', 'speisesaal', 'speiseraum'],
  },
  {
    symbol: 'bed',
    word: ['bed', 'beds', 'guest room', 'guests room'],
    alone: ['gaste'],
    part: ['bedroom', 'schlaf', 'sleep', 'guestroom', 'gastezimmer'],
  },
  {
    symbol: 'toy_brick',
    word: ['kid', 'kids', 'baby', 'toys'],
    part: ['kinder', 'child', 'playroom', 'spielzimmer', 'nursery'],
  },
  {
    symbol: 'gamepad',
    word: ['game', 'games', 'arcade', 'game room'],
    start: ['gaming'],
    part: ['gameroom', 'zocken', 'spielekeller', 'konsole'],
  },
  {
    symbol: 'tv',
    word: ['tv', 'tvs', 'cinema', 'kino', 'film', 'movie', 'movies', 'media', 'beamer', 'home theater', 'home theatre', 'home cinema'],
    part: ['heimkino', 'fernseh', 'cinema', 'kinoraum', 'kinokeller', 'mediaroom', 'hometheater', 'hometheatre'],
  },
  {
    symbol: 'music',
    word: ['studio', 'party', 'band', 'disco', 'jam'],
    part: ['music', 'musik', 'piano', 'klavier', 'proberaum', 'partyraum', 'partykeller'],
  },
  {
    symbol: 'dumbbell',
    word: ['gym'],
    start: ['gym', 'sport'],
    part: ['fitness', 'workout', 'training', 'kraftraum', 'exercise'],
  },
  {
    symbol: 'tools',
    word: ['tools', 'shed', 'schuppen'],
    part: ['workshop', 'werkstatt', 'werkraum', 'werkzeug', 'hobby', 'bastel'],
  },
  {
    symbol: 'car',
    word: ['car', 'cars', 'auto', 'autos'],
    part: ['garage', 'carport'],
  },
  {
    symbol: 'sofa',
    word: ['wohnen', 'den', 'family room', 'sitting room', 'tv lounge'],
    part: ['living', 'wohnzimmer', 'wohnraum', 'wohnstube', 'wohnbereich', 'lounge', 'sofa', 'couch', 'salon', 'stube'],
  },
  {
    symbol: 'desk',
    word: ['study', 'work', 'arbeit', 'arbeiten'],
    start: ['arbeits'],
    part: ['office', 'buro', 'workspace', 'studierzimmer'],
  },
  {
    symbol: 'book',
    word: ['books', 'bucher', 'lesen'],
    start: ['lese'],
    part: ['library', 'bibliothek', 'reading', 'bucherei'],
  },
  {
    symbol: 'coffee',
    word: ['tea', 'tee', 'bistro', 'bar'],
    part: ['cafe', 'coffee', 'kaffee', 'espresso', 'breakfast', 'fruhstuck', 'hausbar', 'homebar', 'kellerbar', 'weinbar', 'cocktailbar', 'minibar'],
  },
  {
    symbol: 'flame',
    word: ['bbq', 'ofen', 'fire'],
    part: ['kamin', 'fireplace', 'feur', 'hearth', 'grill', 'kachelofen'],
  },
  {
    symbol: 'plant',
    word: ['yard', 'backyard', 'lawn', 'rasen', 'plants', 'hof', 'outside', 'outdoor', 'outdoors', 'draussen'],
    part: ['garden', 'garten', 'greenhouse', 'gewachshaus', 'pflanz', 'orangerie', 'innenhof', 'hinterhof', 'courtyard', 'aussenbereich'],
  },
  {
    symbol: 'sun',
    word: ['sun', 'deck', 'porch'],
    part: ['terrace', 'terrass', 'balcony', 'balkon', 'veranda', 'patio', 'sunroom', 'sonne', 'loggia'],
  },
  {
    symbol: 'door',
    word: ['hall', 'hallway', 'lobby', 'door', 'entry'],
    part: ['entrance', 'hallway', 'flur', 'diele', 'eingang', 'foyer', 'vestibule', 'corridor', 'korridor', 'garderobe', 'windfang', 'mudroom'],
  },
  {
    symbol: 'stairs_down',
    word: ['ug', 'unten', 'lower floor', 'lower level'],
    part: ['downstairs', 'basement', 'cellar', 'keller', 'untergeschoss', 'souterrain'],
  },
  {
    symbol: 'stairs_up',
    word: ['og', 'dg', 'oben', 'loft', 'stairs', 'upper floor', 'upper level'],
    part: ['upstairs', 'attic', 'dachboden', 'obergeschoss', 'dachgeschoss', 'mansarde', 'spitzboden', 'treppe', 'staircase', 'stairway'],
  },
  {
    symbol: 'house',
    only: 'speakerGroup',
    word: ['haus', 'house', 'home', 'eg', 'alle', 'all', 'whole house', 'ganzes haus', 'ground floor', 'all rooms', 'alle raume'],
    part: ['everywhere', 'uberall', 'zuhause', 'erdgeschoss', 'wholehouse'],
  },
];

/**
 * The words of a name in two spellings: lower case with accents dropped ("Küche" is "kuche",
 * "Guest" stays "guest"), and the same with the German ae/oe/ue folded ("Kueche" is "kuche").
 * Every entry is tried against both, so English words keep their "ue" ("guest", "blue").
 */
function spellings(text: string): [readonly string[], readonly string[]] {
  const plain = text
    .toLowerCase()
    .replace(/ß/g, 'ss')
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean);
  return [plain, plain.map((token) => token.replace(/ae/g, 'a').replace(/oe/g, 'o').replace(/ue/g, 'u'))];
}

/** Whether the rule knows the word of `tokens` at `at`, or a phrase of its entries that starts there. */
function ruleMatchesAt(rule: Rule, tokens: readonly string[], at: number): boolean {
  const token = tokens[at]!;
  const any = (list: readonly string[] | undefined, test: (entry: string) => boolean) =>
    (list ?? []).some((entry) =>
      entry.includes(' ') ? entry.split(' ').every((part, i) => tokens[at + i] === part) : test(entry),
    );
  return (
    any(rule.word, (entry) => token === entry) ||
    (tokens.length === 1 && any(rule.alone, (entry) => token === entry)) ||
    any(rule.end, (entry) => token.endsWith(entry)) ||
    any(rule.start, (entry) => token.startsWith(entry)) ||
    any(rule.part, (entry) => token.includes(entry))
  );
}

/**
 * The symbol suggested by a room's or speaker group's name (ADR 0118): English and German words,
 * case-insensitive; the first word of the name that a rule knows decides; null when no word is
 * known. Nothing is stored: a rename changes the suggestion.
 */
export function suggestSymbol(name: string, kind: SymbolKind): EntitySymbol | null {
  const [plain, folded] = spellings(name);
  const rules = RULES.filter((rule) => rule.only === undefined || rule.only === kind);
  for (let at = 0; at < plain.length; at++) {
    const rule = rules.find((r) => ruleMatchesAt(r, plain, at) || ruleMatchesAt(r, folded, at));
    if (rule) {
      return rule.symbol;
    }
  }
  return null;
}

/** The symbol a room or group shows: the chosen one, else the suggestion from its name; null keeps the kind's own icon. */
export function shownSymbol(entity: SymbolBearer, kind: SymbolKind): EntitySymbol | null {
  return entity.symbol ?? suggestSymbol(entity.name, kind);
}
