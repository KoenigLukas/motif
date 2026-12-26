export const PUBLIC_ACCOUNT_ROUTES: ReadonlySet<string> = new Set([
  '/signin',
  '/signup',
  '/recover',
  '/recover/link',
]);

/**
 * Account entry routes that render once the server is ready without asking getMe first
 * (signup-and-recovery.md SR-3, ia.md section 4 boot sequence). A visitor who is still
 * signed in keeps the session; nothing on these routes signs them out.
 */
export const NO_GETME_ROUTES: ReadonlySet<string> = new Set([
  '/signup',
  '/recover',
  '/recover/link',
]);

/**
 * Validates and normalizes a ?next= return path so only internal app routes
 * are accepted (rejects protocol-relative URLs, external origins, /api, and /signin).
 */
export function sanitizeNextPath(raw: string | null | undefined): string {
  if (!raw) {
    return '/rooms';
  }
  const trimmed = raw.trim();
  if (
    !trimmed.startsWith('/') ||
    trimmed.startsWith('//') ||
    trimmed.startsWith('/\\') ||
    trimmed.includes('\\') ||
    // eslint-disable-next-line no-control-regex
    /[\u0000-\u001F\u007F]/.test(trimmed)
  ) {
    return '/rooms';
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed, 'https://motif.invalid');
  } catch {
    return '/rooms';
  }
  if (parsed.origin !== 'https://motif.invalid') {
    return '/rooms';
  }
  const { pathname, search } = parsed;
  if (
    pathname === '/' ||
    pathname === '/signin' ||
    pathname.startsWith('/signin/') ||
    /^\/(signup|recover)(\/|$)/i.test(pathname) ||
    pathname === '/api' ||
    pathname.startsWith('/api/')
  ) {
    return '/rooms';
  }
  // Account-link secrets belong in fragments, never in the sign-in query or history state.
  return `${pathname}${search}`;
}

export function buildSignInRedirectPath(pathname: string, search: string): string {
  if (
    pathname === '/' ||
    pathname === '/signin' ||
    pathname.startsWith('/signin/') ||
    /^\/(signup|recover)(\/|$)/i.test(pathname)
  ) {
    return '/signin';
  }
  const sanitized = sanitizeNextPath(`${pathname}${search}`);
  return `/signin?next=${encodeURIComponent(sanitized)}`;
}
