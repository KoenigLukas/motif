import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { useLocation, useNavigationType, type NavigateOptions, type NavigationType } from 'react-router';
import { isWithin } from './paths';

/** What a page is found again with. */
interface Kept {
  /** How far the page was scrolled. */
  readonly top: number;
  /** What was in its search field. */
  readonly query: string;
}

/** What one visit of a page is found again with, and how to note it. */
export interface KeptPlace {
  readonly read: () => Kept;
  readonly keep: (next: Partial<Kept>) => void;
}

/** One page of this tab and the page that led to it. */
interface Visit {
  readonly path: string;
  /** The path with its query: another folder is another page. */
  readonly address: string;
  readonly from: Visit | null;
  readonly place: KeptPlace;
}

const NOTHING: Kept = { top: 0, query: '' };

function keptPlace(kept: Kept): KeptPlace {
  return {
    read: () => kept,
    keep: (next) => {
      kept = { ...kept, ...next };
    },
  };
}

/** Outside the shell nothing is kept. */
const NOWHERE: KeptPlace = { read: () => NOTHING, keep: () => undefined };

/** For the way up and the navigation: the page opens as the reader left it, as with the browser's Back (ADR 0172). */
export const AS_LEFT: NavigateOptions = { state: { asLeft: true } };

const isAsLeft = (state: unknown): boolean => (state as { readonly asLeft?: boolean } | null)?.asLeft === true;

/** Remembers what led to each entry of the browser history, so Back and Forward find it again. */
function createTrail() {
  const visits = new Map<string, Visit>();
  let last: Visit | null = null;
  return ({ key, pathname: path, search, state }: ReturnType<typeof useLocation>, type: NavigationType): Visit => {
    let visit = visits.get(key);
    if (visit?.path !== path) {
      const from: Visit | null = type === 'PUSH' ? last : type === 'REPLACE' ? (last?.from ?? null) : null;
      const address = path + search;
      let before = isAsLeft(state) ? from : null;
      while (before && before.address !== address) before = before.from;
      visit = { path, address, from, place: keptPlace(before?.place.read() ?? NOTHING) };
      visits.set(key, visit);
    }
    last = visit;
    return visit;
  };
}

const VisitContext = createContext<Visit | null>(null);

/** Watches the way through the pages for the hooks below; the shell puts it around every page. */
export function VisitProvider({ children }: { readonly children: ReactNode }) {
  const location = useLocation();
  const type = useNavigationType();
  const [visit] = useState(createTrail);
  return <VisitContext.Provider value={visit(location, type)}>{children}</VisitContext.Provider>;
}

/**
 * Whether the reader came to `page` from `origin`, each with the pages below it (a plan, a log, a play sheet).
 * So a page that belongs to two places can name the right one. After a reload the answer is no.
 */
export function useCameFrom(page: string, origin: string | null): boolean {
  let visit = useContext(VisitContext);
  while (visit && isWithin(visit.path, page)) visit = visit.from;
  return visit !== null && origin !== null && isWithin(visit.path, origin);
}

/** What this visit of the page is found again with. The object changes with the visit only. */
export const useKeptPlace = (): KeptPlace => useContext(VisitContext)?.place ?? NOWHERE;

/** The text of a page's search field: empty on a new visit, as it was left when the reader comes back. */
export function useKeptQuery(): readonly [string, (query: string) => void] {
  const place = useKeptPlace();
  const [query, setQuery] = useState(() => place.read().query);
  useEffect(() => place.keep({ query }), [place, query]);
  return [query, setQuery];
}
