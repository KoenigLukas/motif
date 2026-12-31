import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RacRouterBridge } from '../app/App';
import { LocaleProvider, type Locale } from '../i18n';
import { ANNA_USER, LENA_ADMIN } from '../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';
import { TestRouter } from '../test/router';
import { Nav, PHONE_NAV_QUERY, type NavProps } from './Nav';

mockServerLifecycle('rooms');

function stubPhone(): void {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === PHONE_NAV_QUERY,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
}

function renderNav(props: Partial<NavProps> = {}, locale: Locale = 'en') {
  const all: NavProps = {
    me: ANNA_USER,
    currentPath: '/rooms',
    pendingCount: 0,
    playingCount: 0,
    isSigningOut: false,
    onSignOut: vi.fn(),
    ...props,
  };
  render(
    <LocaleProvider initialLocale={locale}>
      <TestRouter initialEntries={[all.currentPath]}>
        <RacRouterBridge>
          <Nav {...all} />
        </RacRouterBridge>
      </TestRouter>
    </LocaleProvider>,
  );
  return all;
}

const nav = () => screen.getByRole('navigation', { name: /Main|Hauptnavigation/ });
const links = () => within(nav()).getAllByRole('link').map((link) => link.getAttribute('href'));
const current = () => within(nav()).getAllByRole('link', { current: 'page' }).map((link) => link.getAttribute('href'));

describe('Nav', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  // Verifies: FR-APP-002, LF-1, FR-PERM-006
  it.each([
    ['a standard user', ANNA_USER, false, ['/rooms', '/playback', '/speakers', '/profile']],
    ['a library manager', ANNA_USER, true, ['/rooms', '/playback', '/music', '/speakers', '/profile']],
    ['an administrator', LENA_ADMIN, true, ['/rooms', '/playback', '/music', '/speakers', '/admin', '/profile']],
  ])('offers %s these entries, with Sign out beside the profile', async (_who, me, showLibraries, expected) => {
    const onSignOut = vi.fn();
    renderNav({ me, showLibraries, onSignOut });
    expect(links()).toEqual(expected);
    // The column is narrow: a long name is cut, its title has the whole of it.
    expect(within(nav()).getByTitle(me.username)).toHaveTextContent(me.username);
    await userEvent.setup().click(within(nav()).getByRole('button', { name: 'Sign out' }));
    expect(onSignOut).toHaveBeenCalledOnce();
  });

  // Verifies: FR-APP-002, NFR-APP-002
  it.each([
    ['en', ['Home', 'Playing', 'Library', 'Speakers', 'Profile']],
    ['de', ['Start', 'Läuft', 'Bibliothek', 'Lautsprecher', 'Profil']],
  ] as const)('names the entries in %s', (locale, names) => {
    renderNav({ showLibraries: true }, locale);
    const entries = within(nav()).getAllByRole('link');
    names.forEach((name, index) => expect(entries[index]).toHaveAccessibleName(new RegExp(name)));
  });

  // Verifies: FR-APP-002
  it.each([
    ['/rooms/r1', '/rooms'],
    ['/speaker-groups/g1', '/rooms'],
    ['/playback/s1', '/playback'],
    ['/libraries/l1', '/music'],
    ['/music/albums', '/music'],
    ['/speakers/s1/logs', '/speakers'],
    ['/admin/users/u1', '/admin'],
    ['/profile/sessions', '/profile'],
  ])('marks the section of %s as current', (currentPath, entry) => {
    renderNav({ me: LENA_ADMIN, showLibraries: true, currentPath });
    expect(current()).toEqual([entry]);
  });

  // Verifies: FR-APP-002
  it('counts the playbacks only from the second one on, as a sentence', () => {
    renderNav({ playingCount: 1 });
    expect(within(nav()).getByRole('link', { name: 'Playing' })).toBeInTheDocument();
    cleanup();
    renderNav({ playingCount: 3 });
    expect(within(nav()).getByRole('link', { name: /^Playing ?, 3 playbacks are running$/ })).toBeInTheDocument();
  });

  // Verifies: FR-APP-002, FR-APP-013
  it('keeps Speakers, administration, profile and Sign out behind More on a phone', async () => {
    stubPhone();
    const user = userEvent.setup();
    const onSignOut = vi.fn();
    renderNav({ me: LENA_ADMIN, showLibraries: true, pendingCount: 2, currentPath: '/speakers/s1', onSignOut });
    expect(links()).toEqual(['/rooms', '/playback', '/music']);
    const more = within(nav()).getByRole('button', { name: /^More/ });
    expect(more).toHaveAttribute('aria-current', 'true');
    expect(more).toHaveTextContent('2 new speakers');

    await user.click(more);
    const sheet = await screen.findByRole('dialog', { name: 'More' });
    expect(within(sheet).getAllByRole('link').map((link) => link.getAttribute('href'))).toEqual([
      '/speakers',
      '/admin',
      '/profile',
    ]);
    expect(within(sheet).getByRole('link', { current: 'page' })).toHaveAttribute('href', '/speakers');
    await user.click(within(sheet).getByRole('button', { name: 'Sign out' }));
    expect(onSignOut).toHaveBeenCalledOnce();
  });

  // Verifies: FR-APP-002
  it('closes the More sheet on the way to its entry and leaves the focus on the new heading', async () => {
    stubPhone();
    const user = userEvent.setup();
    renderMotifApp('/rooms', { scenario: 'user', track: true });
    await screen.findByRole('heading', { level: 1, name: 'Home' }, WAIT);
    await user.click(within(nav()).getByRole('button', { name: 'More' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'More' })).getByRole('link', { name: /Speakers/ }));
    const heading = await screen.findByRole('heading', { level: 1, name: 'Speakers' }, WAIT);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(latestLocation().pathname).toBe('/speakers');
    await waitFor(() => expect(heading).toHaveFocus());
  });
});
