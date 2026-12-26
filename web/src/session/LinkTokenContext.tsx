import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useLocation, useNavigate, type Location } from 'react-router';

/** The two account-link routes whose address carries a secret token (ia.md section 4, Q2). */
export type LinkRoute = '/signup' | '/recover/link';

export const LINK_ROUTES: readonly LinkRoute[] = ['/signup', '/recover/link'];

type LinkTokens = Readonly<Record<LinkRoute, string | null>>;

const EMPTY_TOKENS: LinkTokens = { '/signup': null, '/recover/link': null };

export function isLinkRoute(pathname: string): pathname is LinkRoute {
  return pathname === '/signup' || pathname === '/recover/link';
}

/**
 * Reads `token` from a `#token=<token>` fragment. Returns '' for a fragment that names
 * the token without a value, and null when the fragment has no token at all.
 */
export function readFragmentToken(hash: string): string | null {
  if (!hash || hash === '#') {
    return null;
  }
  const params = new URLSearchParams(hash.startsWith('#') ? hash.slice(1) : hash);
  const token = params.get('token');
  return token === null ? null : token;
}

function hasFragmentToken(location: Pick<Location, 'pathname' | 'hash'>): boolean {
  return isLinkRoute(location.pathname) && readFragmentToken(location.hash) !== null;
}

interface LinkTokenContextValue {
  readonly tokens: LinkTokens;
  readonly discard: (route: LinkRoute) => void;
}

const LinkTokenContext = createContext<LinkTokenContextValue | null>(null);

/**
 * Holds the signup and recovery link tokens in memory only (FR-APP-010, accessibility.md S2).
 *
 * The token is captured from the address fragment on the first render and on every later
 * navigation to a link route, and the fragment is removed from the address bar with
 * `history.replaceState` in a layout effect. Layout effects run before any passive effect,
 * so the fragment is gone before SessionProvider evaluates the readiness gate (ia.md
 * section 4, boot sequence); a router replace then brings the router's location in line.
 * The token survives the
 * "Server not ready" gate because this provider sits above SessionProvider; it never
 * reaches storage, cookies, `history.state` or the URL, so a reload finds no token.
 * Navigating away from the link route drops the token that route had not redeemed.
 */
export function LinkTokenProvider({ children }: { readonly children: ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();

  const [tokens, setTokens] = useState<LinkTokens>(() => {
    if (!hasFragmentToken(location)) {
      return EMPTY_TOKENS;
    }
    return { ...EMPTY_TOKENS, [location.pathname]: readFragmentToken(location.hash) };
  });
  const lastCapturedKeyRef = useRef<string | null>(hasFragmentToken(location) ? location.key : null);

  // Leaving a link route discards its unredeemed token (signup-and-recovery.md SR-1, S2), so
  // it does not stay in memory for the life of the tab. Staying on the route keeps it, also
  // while the "Server not ready" gate replaces the page (E9). Adjusted during render, the
  // React pattern for state that follows a changed input.
  const [trackedPathname, setTrackedPathname] = useState(location.pathname);
  if (trackedPathname !== location.pathname) {
    setTrackedPathname(location.pathname);
    setTokens((previous) => {
      let next = previous;
      for (const route of LINK_ROUTES) {
        if (route !== location.pathname && next[route] !== null) {
          next = { ...next, [route]: null };
        }
      }
      return next;
    });
  }

  useLayoutEffect(() => {
    if (!hasFragmentToken(location)) {
      return;
    }
    const route = location.pathname as LinkRoute;
    if (lastCapturedKeyRef.current !== location.key) {
      // A later in-app or same-document navigation carried a new link.
      const token = readFragmentToken(location.hash);
      setTokens((previous) => ({ ...previous, [route]: token }));
    }
    lastCapturedKeyRef.current = null;
    // Strip the fragment from the real address at once, before any passive effect (the
    // readiness check) runs. The router listens for history changes only after its own
    // layout effect, so it is told in the passive effect below. history.state is kept as
    // the router wrote it (its key and index only, never a secret).
    if (window.location.pathname === location.pathname && window.location.hash === location.hash) {
      window.history.replaceState(
        window.history.state,
        '',
        `${window.location.pathname}${window.location.search}`,
      );
    }
  }, [location]);

  useEffect(() => {
    if (!hasFragmentToken(location)) {
      return;
    }
    void navigate(
      { pathname: location.pathname, search: location.search, hash: '' },
      { replace: true },
    );
  }, [location, navigate]);

  const discard = useCallback((route: LinkRoute) => {
    setTokens((previous) => (previous[route] === null ? previous : { ...previous, [route]: null }));
  }, []);

  const value = useMemo<LinkTokenContextValue>(() => ({ tokens, discard }), [tokens, discard]);

  return <LinkTokenContext.Provider value={value}>{children}</LinkTokenContext.Provider>;
}

/**
 * Returns the in-memory token of a link route ('' or null when the address carried none)
 * and a function that drops it, for example after the link was redeemed or refused.
 */
export function useLinkToken(route: LinkRoute): {
  readonly token: string | null;
  readonly discard: () => void;
} {
  const ctx = useContext(LinkTokenContext);
  if (!ctx) {
    throw new Error('useLinkToken must be used within a LinkTokenProvider');
  }
  const { tokens, discard } = ctx;
  const token = tokens[route];
  const discardRoute = useCallback(() => discard(route), [discard, route]);
  return { token, discard: discardRoute };
}
