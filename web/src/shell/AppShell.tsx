import { useRef, type ReactNode } from 'react';
import { useLocation } from 'react-router';
import type { Me, PlaybackSession } from '../api';
import { MessagePlaceProvider, SkipLink, ToastRegion, VisitProvider } from '../components';
import type { LiveConnection } from '../live';
import { LiveConnectionNotice } from './LiveConnectionNotice';
import { Nav } from './Nav';
import { PlaybackChoiceProvider } from '../pages/playback/player/ChosenPlayback';
import { SeesLibraryProvider, useSeesLibrary } from '../pages/playback/player/SeesLibrary';
import { useBarsHeight } from './useBarsHeight';
import { useKeptScroll } from './useKeptScroll';
import { PlaybackBar } from './PlaybackBar';
import { UpdateNotice } from './UpdateNotice';
import styles from './AppShell.module.css';

export interface AppShellProps {
  readonly me: Me;
  readonly sessions: readonly PlaybackSession[];
  readonly pendingCount: number;
  readonly isSigningOut: boolean;
  readonly onSignOut: () => void;
  /** The tab's live-updates stream; a lost connection is told in the row of messages (CD2 section 7). */
  readonly liveConnection?: LiveConnection | null;
  readonly children: ReactNode;
}

/**
 * The frame of every signed-in page, with what page and shell share: the chosen playback, the
 * right to the Library and the way through the pages.
 */
export function AppShell(props: AppShellProps) {
  return (
    <SeesLibraryProvider isAdmin={props.me.isAdmin}>
      <PlaybackChoiceProvider sessions={props.sessions} userId={props.me.id}>
        <VisitProvider>
          {/* What fails in the shell and its pages is told in the row of messages (D-277). */}
          <MessagePlaceProvider value="row">
            <ShellFrame {...props} />
          </MessagePlaceProvider>
        </VisitProvider>
      </PlaybackChoiceProvider>
    </SeesLibraryProvider>
  );
}

function ShellFrame({
  me,
  sessions,
  pendingCount,
  isSigningOut,
  onSignOut,
  liveConnection,
  children,
}: AppShellProps) {
  const location = useLocation();
  const showLibraries = useSeesLibrary() === true;

  const shellRef = useRef<HTMLDivElement>(null);
  const barsRef = useBarsHeight(shellRef);
  useKeptScroll(shellRef);

  return (
    <>
      <SkipLink />
      <div ref={shellRef} className={styles.app}>
        <Nav
          me={me}
          currentPath={location.pathname}
          pendingCount={pendingCount}
          playingCount={sessions.length}
          showLibraries={showLibraries}
          isSigningOut={isSigningOut}
          onSignOut={onSignOut}
        />
        {liveConnection ? (
          <>
            <LiveConnectionNotice connection={liveConnection} />
            <UpdateNotice connection={liveConnection} />
          </>
        ) : null}
        <main className={styles.main} id="main" tabIndex={-1}>
          <div className={styles.content}>{children}</div>
        </main>
        {/* The place of the bars over the end of the page; only measured. */}
        <div ref={barsRef} className={styles.barsPlace} aria-hidden="true" />
        {/* Short messages: a row of the measured bars, so they cover neither the bar nor the navigation. */}
        <ToastRegion className={styles.toasts} />
        <PlaybackBar key={me.id} sessions={sessions} />
      </div>
    </>
  );
}
