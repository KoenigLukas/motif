import { Suspense, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { RouterProvider as RacRouterProvider } from 'react-aria-components';
import {
  createBrowserRouter,
  Navigate,
  Route,
  Routes,
  useHref,
  useLocation,
  useNavigate,
  useParams,
  type NavigateOptions,
} from 'react-router';
import { RouterProvider } from 'react-router/dom';
import { type MotifApiClient, type MotifApiClientOptions } from '../api';
import { Alert, Button, FullPageState, Gate, LogoMark, PageLoading, SkipLink, ToastProvider, useToast } from '../components';
import { apiErrorTexts, normalizeNetworkError } from '../errors';
import { LocaleProvider, type MessageId } from '../i18n';
import { NotFoundPage } from '../pages/NotFoundPage';
import { RoomsPage } from '../pages/rooms/RoomsPage';
import vhStyles from '../components/visuallyHidden.module.css';
import { forgetLibraryPlace } from '../pages/libraries/play';
import { playingAddress } from '../pages/playback/player/ChosenPlayback';
import { useSeesLibrary } from '../pages/playback/player/SeesLibrary';
import { AppShell, UprightNote } from '../shell';
import { forgetPlaybackChoice } from '../pages/playback/player/PlaybackBarChoice';
import { isInSpeakersSplit } from '../pages/speakers/speakersSplitAddress';
import { HouseholdProvider } from '../theme';
import { LinkTokenProvider } from '../session/LinkTokenContext';
import {
  AdminHubPage,
  AdminInvitationsPage,
  AdminLibrariesPage,
  AdminLogsPage,
  AdminMonitoringPage,
  AdminPendingSpeakersPage,
  AdminSpotifyPage,
  AdminUserDetailPage,
  AdminUserGroupDetailPage,
  AdminUserGroupsPage,
  AdminUsersPage,
  HousePage,
  LibrariesListPage,
  LibraryFilesPage,
  MusicPage,
  PlaybackPage,
  ProfilePage,
  ProfileSessionsPage,
  RecoverLinkPage,
  RecoverPage,
  RoomDetailPage,
  SignInPage,
  SignupPage,
  SpeakerGroupDetailPage,
  SpeakerLogsPage,
  SpeakersSplitPage,
  usePagesSoon,
} from './laterPages';
import { RouteErrorScreen } from './RouteErrorScreen';
import { ShellLiveViews } from './ShellLiveViews';
import styles from './App.module.css';
import {
  SessionProvider,
  buildSignInRedirectPath,
  sanitizeNextPath,
  useSession,
  type BootPhase,
} from '../session/SessionContext';


declare module 'react-aria-components' {
  interface RouterConfig {
    routerOptions: NavigateOptions;
  }
}

export interface MotifAppProps {
  readonly apiClient?: MotifApiClient;
  readonly apiClientOptions?: Pick<MotifApiClientOptions, 'baseUrl' | 'fetch'>;
  readonly readinessPollMs?: number;
}

/** React Aria links navigate through the data router; exported for the page harness of the unit tests (renderPage in src/test/mockApp.tsx). */
export function RacRouterBridge({ children }: { readonly children: ReactNode }) {
  const navigate = useNavigate();

  return (
    <RacRouterProvider
      navigate={(path, options) => {
        void navigate(path, options);
      }}
      useHref={useHref}
    >
      {children}
    </RacRouterProvider>
  );
}

/** Public account routes reachable without a session (ia.md section 3.1). */
const ACCOUNT_ROUTE_TITLES: Readonly<Record<string, MessageId>> = {
  '/signin': 'shell.title.signIn',
  '/signup': 'shell.title.signUp',
  '/recover': 'shell.title.forgotPassword',
  '/recover/link': 'shell.title.recoverLink',
};

const ACCOUNT_ROUTES: ReadonlySet<string> = new Set(Object.keys(ACCOUNT_ROUTE_TITLES));

/**
 * Account entry pages that are shown in either boot phase. A signed-in visitor who opens a
 * signup or recovery link sees the page and stays signed in (signup-and-recovery.md SR-3:
 * these routes render without getMe; nothing on them signs the user out).
 */
const ENTRY_ROUTES_ANY_PHASE: ReadonlySet<string> = new Set(['/signup', '/recover', '/recover/link']);

function adminScreenTitleId(pathname: string): MessageId {
  if (pathname === '/admin') {
    return 'shell.title.administration';
  }
  if (pathname === '/admin/users') {
    return 'shell.title.users';
  }
  if (/^\/admin\/users\/[^/]+$/.test(pathname)) {
    return 'shell.title.user';
  }
  if (pathname === '/admin/invitations') {
    return 'shell.title.invitations';
  }
  if (pathname === '/admin/pending-speakers') {
    return 'shell.title.pendingSpeakers';
  }
  if (pathname === '/admin/user-groups') {
    return 'shell.title.userGroups';
  }
  if (/^\/admin\/user-groups\/[^/]+$/.test(pathname)) {
    return 'shell.title.userGroup';
  }
  if (pathname === '/admin/libraries') {
    return 'shell.title.libraries';
  }
  if (pathname === '/admin/monitoring/logs') {
    return 'admin.logs.title';
  }
  if (pathname === '/admin/monitoring') {
    return 'admin.monitoring.title';
  }
  // The page sets its own title: whether it exists is only known once the server has said so.
  if (pathname === '/admin/spotify') {
    return 'shell.title.administration';
  }
  return 'errors.unknownRoute.heading';
}

/** Renders an administration page for administrators and the identical Page not found otherwise (FR-PERM-004). */
function AdminOnly({ children }: { readonly children: ReactNode }) {
  const { me } = useSession();
  return me?.isAdmin ? <>{children}</> : <NotFoundPage />;
}

/** The Library for those who have it, Page not found for the others (FR-APP-017). The page answers while that is not known. */
function LibraryOnly({ children }: { readonly children: ReactNode }) {
  return useSeesLibrary() === false ? <NotFoundPage /> : <>{children}</>;
}

function SignInRedirect() {
  const location = useLocation();
  const nextParam = new URLSearchParams(location.search).get('next');
  return <Navigate to={sanitizeNextPath(nextParam)} replace />;
}

/** Home shows rooms and speaker groups together (D-242). What a deleted group had to say goes along. */
function SpeakerGroupsRedirect() {
  const { search, state } = useLocation();
  return <Navigate to={{ pathname: '/rooms', search }} replace state={state} />;
}

/** The old address of a room's plan opens the room in the house (D-289); Back does not come here again. */
function RoomPlanRedirect() {
  const { roomId = '' } = useParams<{ roomId: string }>();
  return <Navigate to={{ pathname: '/house', search: `?room=${encodeURIComponent(roomId)}` }} replace />;
}

function UnauthenticatedFallbackRedirect() {
  const location = useLocation();
  const { suppressNextOnUnauth } = useSession();

  if (suppressNextOnUnauth) {
    return <Navigate to="/signin" replace />;
  }
  return <Navigate to={buildSignInRedirectPath(location.pathname, location.search)} replace />;
}

/**
 * The router matches "/profile/" like "/profile", so the title must too: trailing slashes
 * are dropped before the exact matches below ("/" stays "/").
 */
function normalizeTitlePath(pathname: string): string {
  const trimmed = pathname.replace(/\/+$/, '');
  return trimmed === '' ? '/' : trimmed;
}

const SHEET_END = /\/play\/?$/;

/**
 * Pages that show one item of several: all playbacks on Playing, all speakers beside their list (SK-32). A switch
 * leaves the focus on the control that made it.
 */
const SWITCHING_PAGES: ReadonlySet<string> = new Set(['/playback', '/speakers']);

/**
 * The page an address belongs to, for the focus after a navigation. A play-sheet route is the detail route with the
 * sheet open: opening and closing it moves no focus to the h1.
 */
function focusPage(pathname: string): string {
  if (playingAddress(pathname) !== null) return '/playback';
  if (isInSpeakersSplit(pathname)) return '/speakers';
  return pathname.replace(/^(\/(?:speakers|rooms|speaker-groups)\/[^/]+)\/play\/?$/, '$1');
}

function resolveScreenTitle(
  intl: IntlShape,
  bootPhase: BootPhase,
  rawPathname: string,
  isAdmin: boolean,
): string {
  const pathname = normalizeTitlePath(rawPathname);
  const withBrand = (id: MessageId): string =>
    intl.formatMessage({ id: 'shell.title.format' }, { screen: intl.formatMessage({ id }) });
  switch (bootPhase) {
    case 'booting':
      return intl.formatMessage({ id: 'shell.topBar.brand' });
    case 'not_ready':
      return withBrand('errors.serverNotReady.heading');
    case 'boot_error':
      return withBrand('shell.title.connectionError');
    case 'unauthenticated':
      return withBrand(ACCOUNT_ROUTES.has(pathname) ? ACCOUNT_ROUTE_TITLES[pathname]! : 'shell.title.signIn');
    case 'authenticated': {
      if (ENTRY_ROUTES_ANY_PHASE.has(pathname)) {
        return withBrand(ACCOUNT_ROUTE_TITLES[pathname]!);
      }
      if (pathname === '/speakers' || pathname.startsWith('/speakers/')) {
        return withBrand('shell.nav.speakers');
      }
      // Home holds the rooms and the speaker groups; the page of one of them sets its own title.
      if (pathname === '/' || /^\/(rooms|speaker-groups)(\/|$)/.test(pathname)) {
        return withBrand('shell.nav.rooms');
      }
      if (pathname === '/house') {
        return withBrand('house.title');
      }
      if (/^\/(music|libraries)(\/|$)/.test(pathname)) {
        return withBrand('shell.nav.library');
      }
      if (pathname === '/profile') {
        return withBrand('shell.nav.profile');
      }
      if (pathname === '/profile/sessions') {
        return withBrand('shell.title.signInSessions');
      }
      if (pathname === '/playback' || pathname.startsWith('/playback/')) {
        return withBrand('shell.title.playback');
      }
      if (pathname === '/admin' || pathname.startsWith('/admin/')) {
        return withBrand(isAdmin ? adminScreenTitleId(pathname) : 'errors.unknownRoute.heading');
      }
      return withBrand('errors.unknownRoute.heading');
    }
  }
}

/** The readiness gate (FR-OPS-008): the session context asks again by itself, "Try now" asks at once. */
function ServerNotReady({ onTryNow }: { readonly onTryNow: () => Promise<void> }) {
  const intl = useIntl();
  const [attempt, setAttempt] = useState<'none' | 'asking' | 'failed'>('none');
  return (
    <>
      <SkipLink />
      <FullPageState
        showBrandHeader
        title={intl.formatMessage({ id: 'errors.serverNotReady.heading' })}
        statusText={intl.formatMessage({
          id: attempt === 'failed' ? 'account.notReady.stillNotReady' : 'account.notReady.opensByItself',
        })}
        action={
          <Button
            isPending={attempt === 'asking'}
            onPress={() => {
              setAttempt('asking');
              void onTryNow().finally(() => setAttempt('failed'));
            }}
          >
            {intl.formatMessage({ id: 'account.notReady.tryNow' })}
          </Button>
        }
      />
    </>
  );
}

function AppContent() {
  const location = useLocation();
  const {
    bootPhase,
    me,
    sessions,
    pendingCount,
    bootError,
    isSigningOut,
    checkReadiness,
    retryBoot,
    signOut,
    liveConnection,
  } = useSession();
  const { toasts, clearToasts } = useToast();
  const intl = useIntl();

  // Background toasts belong to the signed-in session; the session end drops them with the data.
  useEffect(() => {
    if (bootPhase !== 'authenticated') {
      clearToasts();
    }
  }, [bootPhase, clearToasts]);
  // An answer may still come after the sign-out: its toast would wait there for the next user of the tab.
  // What the sign-out itself has to say is an alert on the sign-in page.
  useLayoutEffect(() => {
    if (bootPhase === 'unauthenticated' && toasts.length > 0) {
      clearToasts();
    }
  }, [bootPhase, toasts, clearToasts]);

  usePagesSoon(bootPhase === 'authenticated');
  const settledRef = useRef(false);
  const lastPathRef = useRef(location.pathname);
  const lastBootPhaseRef = useRef<BootPhase>(bootPhase);

  // The session view (/playback/:sessionId) sets its own title ("Playback on Patio", "Page not
  // found"); this one stays constant there, so it never overrides the page's.
  const title = resolveScreenTitle(intl, bootPhase, location.pathname, Boolean(me?.isAdmin));

  useEffect(() => {
    if (bootPhase === 'unauthenticated') forgetPlaybackChoice();
    if (bootPhase === 'unauthenticated') forgetLibraryPlace();
  }, [bootPhase]);

  useLayoutEffect(() => {
    document.title = title;
  }, [title]);

  useLayoutEffect(() => {
    const isInitialRedirect =
      (bootPhase === 'authenticated' &&
        (location.pathname === '/' || location.pathname === '/signin')) ||
      (bootPhase === 'unauthenticated' && !ACCOUNT_ROUTES.has(location.pathname));

    if (bootPhase === 'booting' || isInitialRedirect) {
      lastBootPhaseRef.current = bootPhase;
      return;
    }

    const [lastPath, path] = [lastPathRef.current, location.pathname];
    lastPathRef.current = path;
    if (!settledRef.current) {
      settledRef.current = true;
      lastBootPhaseRef.current = bootPhase;
      return;
    }

    // Both at the width of now, so a resize alone is no change of the page.
    const [lastPage, page] = [focusPage(lastPath), focusPage(path)];
    const pageChanged = lastPage !== page;
    // The sheet takes and returns the focus itself (SP-10).
    const switched = SWITCHING_PAGES.has(page) && lastPath !== path && !SHEET_END.test(lastPath) && !SHEET_END.test(path);
    const phaseChanged = lastBootPhaseRef.current !== bootPhase;
    lastBootPhaseRef.current = bootPhase;

    const focusLost = document.activeElement === null || document.activeElement === document.body;
    if (pageChanged || phaseChanged || (switched && focusLost)) {
      const target =
        document.querySelector<HTMLElement>('main h1, h1') ?? document.getElementById('main');
      target?.focus();
    }
  }, [bootPhase, location.pathname]);

  if (bootPhase === 'booting') {
    return (
      <>
        <SkipLink />
        {/* Usually gone in a moment: only the logo on the page, no pane that would flash. The words come when it lasts. */}
        <main className={styles.boot} id="main" tabIndex={-1}>
          <LogoMark state="roll" className={styles.bootLogo} />
          <h1 tabIndex={-1} className={vhStyles.visuallyHidden}>
            {intl.formatMessage({ id: 'shell.boot.loadingTitle' })}
          </h1>
          <p role="status" className={styles.bootStatus}>
            {intl.formatMessage({ id: 'shell.boot.loadingStatus' })}
          </p>
        </main>
      </>
    );
  }

  if (bootPhase === 'not_ready') {
    return <ServerNotReady onTryNow={checkReadiness} />;
  }

  if (bootPhase === 'boot_error') {
    const bootTexts = apiErrorTexts(intl, bootError ?? normalizeNetworkError());
    return (
      <>
        <SkipLink />
        <Gate title={intl.formatMessage({ id: 'shell.title.connectionError' })} logo="gone">
          <Alert
            variant="danger"
            title={bootTexts.message}
            body={bootError && bootError.kind !== 'network' ? (bootTexts.recovery ?? undefined) : undefined}
            details={bootTexts.detailsText ?? undefined}
          />
          <Button
            variant="primary"
            fullWidth
            className={styles.action}
            onPress={() => {
              void retryBoot();
            }}
          >
            {intl.formatMessage({ id: 'common.action.retry' })}
          </Button>
        </Gate>
      </>
    );
  }

  if (bootPhase === 'unauthenticated' || !me || ENTRY_ROUTES_ANY_PHASE.has(location.pathname)) {
    return (
      <Suspense fallback={<PageLoading />}>
      <Routes>
        <Route path="/signin" element={<SignInPage />} />
        <Route path="/signup" element={<SignupPage />} />
        <Route path="/recover" element={<RecoverPage />} />
        <Route path="/recover/link" element={<RecoverLinkPage />} />
        <Route path="*" element={<UnauthenticatedFallbackRedirect />} />
      </Routes>
      </Suspense>
    );
  }

  return (
    <HouseholdProvider>
      <AppShell
        me={me}
        sessions={sessions}
        pendingCount={pendingCount}
        isSigningOut={isSigningOut}
        onSignOut={() => {
          void signOut();
        }}
        liveConnection={liveConnection}
      >
        <ShellLiveViews />
        <Suspense fallback={<PageLoading />}>
        <Routes>
          <Route path="/" element={<Navigate to="/rooms" replace />} />
          <Route path="/signin" element={<SignInRedirect />} />
          {/* One element for the list and a speaker: side by side in a wide window, so a switch keeps the list. */}
          <Route path="/speakers" element={<SpeakersSplitPage />} />
          {/* The optional "play" segment is the play-sheet route over the detail page (start-playback
              SP-5): the same element, so opening and closing the sheet never remounts the page. */}
          <Route path="/speakers/:speakerId/play?" element={<SpeakersSplitPage />} />
          <Route path="/speakers/:speakerId/logs" element={<AdminOnly><SpeakerLogsPage /></AdminOnly>} />
          <Route path="/rooms" element={<RoomsPage />} />
          <Route path="/rooms/:roomId/play?" element={<RoomDetailPage />} />
          <Route path="/rooms/:roomId/plan" element={<RoomPlanRedirect />} />
          <Route path="/house" element={<HousePage />} />
          <Route path="/speaker-groups" element={<SpeakerGroupsRedirect />} />
          <Route path="/speaker-groups/:speakerGroupId/play?" element={<SpeakerGroupDetailPage />} />
          {/* One element for every view, so a switch keeps the search and the places. */}
          <Route path="/music/:section?/:key?" element={<LibraryOnly><MusicPage /></LibraryOnly>} />
          <Route path="/libraries" element={<LibraryOnly><LibrariesListPage /></LibraryOnly>} />
          <Route path="/libraries/:libraryId" element={<LibraryOnly><LibraryFilesPage /></LibraryOnly>} />
          <Route path="/profile" element={<ProfilePage />} />
          <Route path="/profile/sessions" element={<ProfileSessionsPage />} />
          {/* One element for both addresses, so a switch between playbacks never remounts Playing. */}
          <Route path="/playback/:sessionId?" element={<PlaybackPage />} />
          <Route path="/admin" element={<AdminOnly><AdminHubPage /></AdminOnly>} />
          <Route path="/admin/users" element={<AdminOnly><AdminUsersPage /></AdminOnly>} />
          <Route
            path="/admin/users/:userId"
            element={<AdminOnly><AdminUserDetailPage /></AdminOnly>}
          />
          <Route
            path="/admin/invitations"
            element={<AdminOnly><AdminInvitationsPage /></AdminOnly>}
          />
          <Route
            path="/admin/pending-speakers"
            element={<AdminOnly><AdminPendingSpeakersPage /></AdminOnly>}
          />
          <Route path="/admin/user-groups" element={<AdminOnly><AdminUserGroupsPage /></AdminOnly>} />
          <Route
            path="/admin/user-groups/:userGroupId"
            element={<AdminOnly><AdminUserGroupDetailPage /></AdminOnly>}
          />
          <Route path="/admin/libraries" element={<AdminOnly><AdminLibrariesPage /></AdminOnly>} />
          <Route path="/admin/monitoring/logs" element={<AdminOnly><AdminLogsPage /></AdminOnly>} />
          <Route path="/admin/monitoring" element={<AdminOnly><AdminMonitoringPage /></AdminOnly>} />
          <Route path="/admin/spotify" element={<AdminOnly><AdminSpotifyPage /></AdminOnly>} />
          <Route path="*" element={<NotFoundPage />} />
        </Routes>
        </Suspense>
      </AppShell>
    </HouseholdProvider>
  );
}

/**
 * The application root below the router; render it as the element of a data router's splat route:
 * the browser data router of `App` (production) or the memory data router of `TestRouter` (Vitest
 * tests). The leave guards use `useBlocker`, which needs a data router.
 */
export function MotifApp({ apiClient, apiClientOptions, readinessPollMs }: MotifAppProps) {
  return (
    <RacRouterBridge>
      {/* The shell renders the toast strip itself (CD2 N4). */}
      <ToastProvider renderRegion={false}>
        <LinkTokenProvider>
          <SessionProvider
            apiClient={apiClient}
            apiClientOptions={apiClientOptions}
            readinessPollMs={readinessPollMs}
          >
            <AppContent />
          </SessionProvider>
        </LinkTokenProvider>
      </ToastProvider>
      <UprightNote />
    </RacRouterBridge>
  );
}

/**
 * One splat route: the screens stay the `<Routes>` tree of `AppContent`; the data router is there
 * for `useBlocker` (the leave guards, FEAT-022). A render error below it shows `RouteErrorScreen`.
 */
function createAppRouter() {
  return createBrowserRouter([{ path: '*', element: <MotifApp />, errorElement: <RouteErrorScreen /> }]);
}

export function App() {
  // One router per mounted App (production mounts it once); a test that renders App again gets a
  // fresh router on the address it set.
  const [router] = useState(createAppRouter);
  return (
    <LocaleProvider>
      <RouterProvider router={router} />
    </LocaleProvider>
  );
}

export default App;
