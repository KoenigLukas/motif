import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RouterProvider } from 'react-aria-components';
import { useHref, useNavigate } from 'react-router';
import { TestRouter } from '../test/router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { MotifApiClient } from '../api';
import { SessionProvider } from '../session/SessionContext';
import { ToastProvider, useToast } from '../components';
import type { PlaybackSession } from '../api';
import {
  ANNA_USER,
  KITCHEN_PLAYBACK_SESSION,
  LENA_ADMIN,
  LIVING_ROOM_PLAYBACK_SESSION,
  MOCK_IDS,
} from '../mock/scenarios';
import { PlaybackChoiceProvider } from '../pages/playback/player/ChosenPlayback';
import { AppShell, PlaybackBar, type PlaybackBarProps } from './index';

function TestRouterWrapper({
  initialEntries = ['/speakers'],
  children,
}: {
  readonly initialEntries?: string[];
  readonly children: React.ReactNode;
}) {
  return (
    <TestRouter initialEntries={initialEntries}>
      <ToastProvider renderRegion={false}>
        <SessionProvider apiClient={IDLE_API}>
          <RacBridge>{children}</RacBridge>
        </SessionProvider>
      </ToastProvider>
    </TestRouter>
  );
}

/**
 * The bar reads the session context for Stop and the pairing cue. These tests render the shell
 * with props only, so the provider gets a client whose boot read never answers: nothing changes
 * under them. Stop against the mock server is tested in PlaybackBar.test.tsx.
 */
const IDLE_API = {
  getReadiness: () => new Promise(() => undefined),
} as unknown as MotifApiClient;

function RacBridge({ children }: { readonly children: React.ReactNode }) {
  const navigate = useNavigate();
  return (
    <RouterProvider
      navigate={(path, options) => {
        void navigate(path, options);
      }}
      useHref={useHref}
    >
      {children}
    </RouterProvider>
  );
}

/** The bar with the choice the shell holds for it. */
function ShellBar({ sessions }: PlaybackBarProps) {
  return (
    <PlaybackChoiceProvider sessions={sessions} userId={undefined}>
      <PlaybackBar sessions={sessions} />
    </PlaybackChoiceProvider>
  );
}

describe('AppShell and PlaybackBar', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    sessionStorage.clear();
  });

  // Verifies: FR-APP-002
  it('renders Administration with pending-speaker count badge only for administrators', () => {
    render(
      <TestRouterWrapper initialEntries={['/admin']}>
        <AppShell
          me={LENA_ADMIN}
          sessions={[KITCHEN_PLAYBACK_SESSION, LIVING_ROOM_PLAYBACK_SESSION]}
          pendingCount={2}
          isSigningOut={false}
          onSignOut={vi.fn()}
        >
          <h1 tabIndex={-1}>Administration</h1>
        </AppShell>
      </TestRouterWrapper>,
    );

    const nav = screen.getByRole('navigation', { name: 'Main' });
    const navLinks = within(nav).getAllByRole('link');
    expect(navLinks).toHaveLength(6);

    const adminLink = within(nav).getByRole('link', { name: /Administration/i });
    expect(adminLink).toHaveAttribute('aria-current', 'page');
    expect(adminLink).toHaveTextContent('Administration2, 2 new speakers');
    // The name and role of the signed-in user, once the top bar's, stand with the profile entry.
    expect(nav).toHaveTextContent('Lena, ProfileAdministrator');
  });

  // Verifies: FR-APP-006
  // Verifies: NFR-APP-001
  it('renders PlaybackBar states accurately and omits it when empty (FR-APP-016)', () => {
    const { container, rerender } = render(
      <TestRouterWrapper>
        <ShellBar sessions={[]} />
      </TestRouterWrapper>,
    );
    expect(container).toBeEmptyDOMElement();

    // Waiting Bluetooth source must NEVER claim "Playing"
    const waitingSession: PlaybackSession = {
      ...KITCHEN_PLAYBACK_SESSION,
      origin: { kind: 'speaker', id: KITCHEN_PLAYBACK_SESSION.members[0]!.speaker.id },
      lifecycle: 'active',
      sourceStatus: 'waiting',
    };
    rerender(
      <TestRouterWrapper>
        <ShellBar sessions={[waitingSession]} />
      </TestRouterWrapper>,
    );
    const region = screen.getByRole('region', { name: 'Now playing' });
    // PB-3, D-206: the session carries its origin's name, so it shows at once.
    expect(region).toHaveTextContent('Kitchen');
    expect(region).toHaveTextContent('Waiting for a phone');
    expect(region).not.toHaveTextContent('Playing');
    expect(within(region).getByRole('link')).toHaveAttribute(
      'href',
      `/playback/${waitingSession.id}`,
    );

    // Single connected file session
    const fileSession: PlaybackSession = {
      ...KITCHEN_PLAYBACK_SESSION,
      origin: { kind: 'speakerGroup', id: KITCHEN_PLAYBACK_SESSION.origin.id },
      source: { kind: 'file', displayName: 'Morning Jazz' },
      lifecycle: 'active',
      sourceStatus: 'connected',
    };
    rerender(
      <TestRouterWrapper>
        <ShellBar sessions={[fileSession]} />
      </TestRouterWrapper>,
    );
    // The dock keeps the same landmark for a file session.
    const fileRegion = screen.getByRole('region', { name: 'Now playing' });
    expect(fileRegion).not.toHaveTextContent('Speaker group');
    expect(fileRegion).toHaveTextContent('Songs');
    expect(fileRegion).toHaveTextContent('Playing');

    // Other lifecycle/source states per ia.md section 5
    const states: Array<[Pick<PlaybackSession, 'lifecycle' | 'sourceStatus'>, string]> = [
      [{ lifecycle: 'starting', sourceStatus: 'waiting' }, 'Starting'],
      [{ lifecycle: 'stopping', sourceStatus: 'connected' }, 'Stopping'],
      [{ lifecycle: 'ending', sourceStatus: 'connected' }, 'Ending'],
      [{ lifecycle: 'active', sourceStatus: 'paused' }, 'Paused'],
      [{ lifecycle: 'active', sourceStatus: 'reconnect_wait' }, 'Phone disconnected'],
      [{ lifecycle: 'active', sourceStatus: 'source_error' }, 'Source failed'],
    ];
    for (const [patch, expectedLabel] of states) {
      rerender(
        <TestRouterWrapper>
          <ShellBar sessions={[{ ...KITCHEN_PLAYBACK_SESSION, ...patch }]} />
        </TestRouterWrapper>,
      );
      expect(screen.getByRole('region', { name: 'Now playing' })).toHaveTextContent(expectedLabel);
    }

    // Another session arriving leaves the current target and its controls in place.
    rerender(
      <TestRouterWrapper>
        <ShellBar sessions={[KITCHEN_PLAYBACK_SESSION, LIVING_ROOM_PLAYBACK_SESSION]} />
      </TestRouterWrapper>,
    );
    const multiRegion = screen.getByRole('region', { name: 'Now playing' });
    expect(multiRegion).not.toHaveTextContent('Living room left');
    expect(multiRegion).toHaveTextContent('Playing');
    expect(within(multiRegion).getByRole('group', { name: 'Playback on Kitchen' })).toBeInTheDocument();
    expect(within(multiRegion).getByRole('button', { name: 'Stop playback on Kitchen' })).toBeInTheDocument();
    expect(within(multiRegion).getByRole('button', { name: /^Living room: / })).not.toHaveAttribute('aria-current');
  });

  // Verifies: FR-APP-002, NFR-APP-002 (A2: the page's own link leads back, the shell has none; A22: messages above the bar)
  it('has no way back of its own and shows a short message between the page and the player bar', async () => {
    function Greeter() {
      const { addToast } = useToast();
      return <button type="button" onClick={() => addToast({ variant: 'success', title: 'Saved.' })}>Save</button>;
    }
    render(
      <TestRouterWrapper initialEntries={[`/speakers/${MOCK_IDS.kitchenSpeaker}`]}>
        <AppShell me={ANNA_USER} sessions={[KITCHEN_PLAYBACK_SESSION]} pendingCount={0} isSigningOut={false} onSignOut={vi.fn()}>
          <h1 tabIndex={-1}>Kitchen</h1>
          <Greeter />
        </AppShell>
      </TestRouterWrapper>,
    );
    expect(screen.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    const message = screen.getByText('Saved.');
    const follows = Node.DOCUMENT_POSITION_FOLLOWING;
    expect(screen.getByRole('main').compareDocumentPosition(message) & follows).toBeTruthy();
    expect(message.compareDocumentPosition(screen.getByRole('region', { name: 'Now playing' })) & follows).toBeTruthy();
  });
});
