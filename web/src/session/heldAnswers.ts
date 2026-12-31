import type { LibraryFolder, Queue } from '../api';

/** How many folders and queues a tab keeps; each may have thousands of rows. */
const FOLDERS = 20;
const QUEUES = 3;
/** How many answers of the music views a tab keeps. */
const MUSIC = 40;

/** The last answer of one read. */
export interface HeldAnswer<T> {
  readonly get: () => T | undefined;
  /** Keeps an answer and returns it, or the one before if both say the same. */
  readonly put: (answer: T) => T;
  /** The server refused the read. */
  readonly drop: () => void;
}

/** The last answers of one kind of read, the ones used last. */
export interface HeldByKey<T> {
  readonly get: (key: string) => T | undefined;
  /**
   * Keeps an answer and returns it with every row of the one before that did not change, as the same object: a
   * list draws only the rows that are new to it. An answer that says the same is the one before.
   */
  readonly put: (key: string, answer: T) => T;
  /** The server refused the read or says there is nothing any more. */
  readonly drop: (key: string) => void;
  /** The answer of one key by itself (`useHeldAnswer`). */
  readonly of: (key: string) => HeldAnswer<T>;
}

/**
 * What a page shows at once when it opens again, while it reads anew (ADR 0170). It belongs to one signed-in
 * user: another one, or none, begins with a new one (`forgetHeld`). So a reader puts its answer into the one it
 * had when it asked, and an answer that comes after a sign-out reaches nobody. It is never an answer by itself:
 * whoever shows one of these reads as well.
 */
export interface HeldAnswers {
  /** By library, folder and sort. */
  readonly folders: HeldByKey<LibraryFolder>;
  /** By the ID of the playback. */
  readonly queues: HeldByKey<Queue>;
  /** By the view of the music and what it asks for; every reader of one key holds the same type. */
  readonly music: <T>(key: string) => HeldAnswer<T>;
  /** A small list a page is built from; every reader of one name holds the same type (`useResource`). */
  readonly list: <T>(name: 'libraries' | 'rooms' | 'speakerGroups' | 'speakers' | 'places') => HeldAnswer<T>;
}

/** Whether two values of a JSON answer say the same. */
export function isSame(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false;
  if (a instanceof Map && b instanceof Map) return isSame([...a], [...b]);
  const keys = Object.keys(a);
  return (
    keys.length === Object.keys(b).length &&
    keys.every((key) => key in b && isSame(a[key as keyof typeof a], b[key as keyof typeof b]))
  );
}

/** `next` with the rows of `before` that did not change; `before` itself when none did. */
export function keepRows<R extends { readonly itemId: string }>(before: readonly R[], next: readonly R[]): readonly R[] {
  let byId: Map<string, R> | null = null;
  const rows = next.map((row, index) => {
    const there = before[index];
    if (there !== undefined && isSame(there, row)) return there;
    // The rows moved: look for it by its ID.
    byId ??= new Map(before.map((entry) => [entry.itemId, entry]));
    const known = byId.get(row.itemId);
    return known !== undefined && isSame(known, row) ? known : row;
  });
  return rows.length === before.length && rows.every((row, index) => row === before[index]) ? before : rows;
}

function createHeld<T extends object>(limit: number, rowsOf: keyof T): HeldByKey<T> {
  const answers = new Map<string, T>();
  const get = (key: string) => {
    const answer = answers.get(key);
    if (answer !== undefined) {
      answers.delete(key);
      answers.set(key, answer);
    }
    return answer;
  };
  const kept: HeldByKey<T> = {
    get,
    drop: (key) => void answers.delete(key),
    of: (key) => ({ get: () => get(key), put: (answer) => kept.put(key, answer), drop: () => kept.drop(key) }),
    put: (key, answer) => {
      const before = get(key);
      let next = answer;
      if (before !== undefined && before !== answer) {
        type Row = { readonly itemId: string };
        const rows = keepRows(before[rowsOf] as readonly Row[], answer[rowsOf] as readonly Row[]);
        next = { ...answer, [rowsOf]: rows };
        if (isSame(before, next)) next = before;
      }
      answers.delete(key);
      answers.set(key, next);
      if (answers.size > limit) answers.delete(answers.keys().next().value!);
      return next;
    },
  };
  return kept;
}

/** Whole answers by name, without a look at their rows; from `limit` on the one used longest ago goes. */
function createNamed(limit = Infinity) {
  const answers = new Map<string, unknown>();
  return <T>(name: string): HeldAnswer<T> => ({
    get: () => answers.get(name) as T | undefined,
    drop: () => void answers.delete(name),
    put: (answer: T) => {
      const before = answers.get(name) as T | undefined;
      const next = before !== undefined && isSame(before, answer) ? before : answer;
      answers.delete(name);
      answers.set(name, next);
      if (answers.size > limit) answers.delete(answers.keys().next().value!);
      return next;
    },
  });
}

export function createHeldAnswers(): HeldAnswers {
  return {
    folders: createHeld<LibraryFolder>(FOLDERS, 'entries'),
    queues: createHeld<Queue>(QUEUES, 'items'),
    music: createNamed(MUSIC),
    list: createNamed(),
  };
}
