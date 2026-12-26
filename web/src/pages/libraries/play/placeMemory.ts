import type { Place } from './readPlaces';

/** The place this user picked in the Library, in this browser tab. IDs only. */
export const LIBRARY_PLACE_KEY = 'motif.library.place';
/** The library this user opened last, in this browser tab. */
export const LAST_LIBRARY_KEY = 'motif.library.last';

export type PlaceRef = Pick<Place, 'kind' | 'id'>;

/** What this user kept in the tab; null for another user, or when nothing readable is there. */
function readOwn<T extends object>(key: string, userId: string | undefined): Partial<T> | null {
  try {
    const stored = JSON.parse(sessionStorage.getItem(key) ?? 'null') as (Partial<T> & { user?: string }) | null;
    return stored !== null && userId !== undefined && stored.user === userId ? stored : null;
  } catch {
    return null;
  }
}

function storeOwn(key: string, userId: string | undefined, value: object): void {
  if (userId === undefined) return;
  try {
    sessionStorage.setItem(key, JSON.stringify({ user: userId, ...value }));
  } catch {
    // Storage is refused: the choice lasts as long as the page.
  }
}

export function readLibraryPlace(userId: string | undefined): PlaceRef | null {
  const { kind, id } = readOwn<PlaceRef>(LIBRARY_PLACE_KEY, userId) ?? {};
  return kind !== undefined && id !== undefined ? { kind, id } : null;
}

export function storeLibraryPlace(userId: string | undefined, { kind, id }: PlaceRef): void {
  storeOwn(LIBRARY_PLACE_KEY, userId, { kind, id });
}

export function readLastLibrary(userId: string | undefined): string | null {
  return readOwn<{ id: string }>(LAST_LIBRARY_KEY, userId)?.id ?? null;
}

export function storeLastLibrary(userId: string | undefined, id: string): void {
  storeOwn(LAST_LIBRARY_KEY, userId, { id });
}

/** Forgets both: they name a user, a place and a library, so they end with the session of this tab. */
export function forgetLibraryPlace(): void {
  try {
    sessionStorage.removeItem(LIBRARY_PLACE_KEY);
    sessionStorage.removeItem(LAST_LIBRARY_KEY);
  } catch {
    // Storage is refused: nothing was kept.
  }
}
