import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { createErrorResponse } from '../../mock/routes/common';
import { ANNA_USER, MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderMotifApp, renderPage } from '../../test/mockApp';
import { LibrariesAdminPage } from './LibraryDialogs';

const { server, store, controls } = mockServerLifecycle('libraries');

const live = createStreamEmitter(store);

function renderList(scenario: MockScenarioName = 'libraries', locale: 'en' | 'de' = 'en') {
  store.reset(scenario);
  return renderPage('/admin/libraries', { '/admin/libraries': <LibrariesAdminPage /> }, { locale: locale });
}

async function list() {
  return screen.findByRole('list', { name: 'Libraries' });
}

function row(name: string): HTMLElement {
  // `hidden`: the list is aria-hidden while a dialog is open.
  return screen.getByText(name, { selector: '[data-library-id]' }).closest('li') as HTMLElement;
}

/** Chooses an item of the row's "More actions" menu (LB-5, LB-9, LB-11 to LB-13). */
async function rowAction(user: ReturnType<typeof userEvent.setup>, name: string, item: string) {
  await user.click(within(row(name)).getByRole('button', { name: `More actions for ${name}` }));
  await user.click(await screen.findByRole('menuitem', { name: item }));
}

/** The part of a library row that opens below it: the unavailable note and the failure alert. */
function detail(name: string): HTMLElement {
  return row(name);
}

describe('C6.5 library administration list (LB)', { timeout: 20_000 }, () => {

  // Verifies: FR-AUDIO-012 (publication), FR-AUDIO-015 (Missing mount is never shown as healthy), NFR-APP-002
  it('LB-2 says one thing per row: what is unusual, or when it was checked, and keeps the rest for the dialog', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    expect(row('Music')).toHaveTextContent(/Checked (\d{1,2} \w{3}|\d\d:\d\d)/);
    expect(row('Music')).not.toHaveTextContent(/Published|Read-only|Disabled/);
    expect(row('Music').querySelector('[title="/srv/music"]')).toHaveTextContent('/srv/music');
    expect(row('Podcasts')).toHaveTextContent('Unpublished');
    // Unpublished matters more than not checked yet; the dialog says both.
    expect(row('New share')).not.toHaveTextContent('Not checked yet');
    expect(row('Radio recordings')).toHaveTextContent('Disabled');
    expect(row('Radio recordings')).not.toHaveTextContent(/Checked|ublished/);
    // Not readable: the reason alone, and the warning in place of the records.
    expect(row('Old archive')).toHaveTextContent("Can't be read. Is the share mounted?");
    expect(row('Old archive')).not.toHaveTextContent('Not available');
    expect(row('Old archive').querySelector('[data-icon="alert-warning"]')).not.toBeNull();
    await rowAction(user, 'Family NAS', 'Edit');
    const dialog = await screen.findByRole('alertdialog', { name: 'Edit library' });
    expect(within(dialog).getByText('NAS share · Read-only')).toBeInTheDocument();
    expect(within(dialog).getByText(/^Published · Checked \d{1,2} \w{3}, \d\d:\d\d$/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Expected mount source')).toHaveValue('//nas.local/family');
  });

  // Verifies: FR-AUDIO-021
  it('asks for no cover of a library that cannot be read, even when the answer names some', async () => {
    store.reset('libraries');
    server.use(
      http.get('*/libraries', () =>
        HttpResponse.json({
          items: [
            {
              id: LIBRARY_IDS.musicLibrary,
              name: 'Offline share',
              published: true,
              rights: ['manage', 'use'],
              canUpload: false,
              kind: 'nas_mount',
              enabled: true,
              availability: 'unavailable',
              availabilityCheckedAt: '2026-11-20T08:00:00Z',
              newestCovers: [LIBRARY_IDS.musicLibrary],
            },
          ],
        }),
      ),
    );
    renderPage('/admin/libraries', { '/admin/libraries': <LibrariesAdminPage /> }, { locale: 'en' });
    await list();
    expect(row('Offline share').querySelector('[data-icon="alert-warning"]')).not.toBeNull();
    expect(row('Offline share').querySelector('img')).toBeNull();
  });

  // Verifies: FR-AUDIO-021
  it('keeps the covers of a row when the answer to Publish replaces it', async () => {
    const user = userEvent.setup();
    renderList('libraries-rights');
    await list();
    const covers = () => [...row('Uploads').querySelectorAll('img[data-place]')].map((img) => img.getAttribute('src'));
    row('Uploads').querySelectorAll('img').forEach((img) => fireEvent.load(img));
    const before = covers();
    expect(before.length).toBeGreaterThan(0);
    await rowAction(user, 'Uploads', 'Publish');
    await user.click(await screen.findByRole('button', { name: 'Publish library' }));
    await waitFor(() => expect(row('Uploads')).not.toHaveTextContent('Unpublished'));
    expect(covers()).toEqual(before);
  });

  // Verifies: FR-APP-003 (rights change while the page is open)
  it('LB-14/E12 leads to Page not found when a rights event shows the user is no longer an administrator', async () => {
    // The app's routing (AdminOnly) shows Page not found, so this case renders the whole app.
    store.reset('libraries');
    renderMotifApp('/admin/libraries');
    await list();
    await live.whenOpen();
    store.setUser(ANNA_USER);
    live.changed('rights');
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-006 (ADR 0145: the switch turns at once), NFR-APP-002
  it('LB-10 turns the switch and the state at once, and the last of several presses wins', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const asked: boolean[] = [];
    server.use(
      http.patch('*/libraries/:libraryId', async ({ request }) => {
        const { enabled } = (await request.json()) as { enabled: boolean };
        asked.push(enabled);
        await gate;
        return HttpResponse.json({
          id: LIBRARY_IDS.musicLibrary,
          name: 'Music',
          kind: 'server_folder',
          rootPath: '/srv/music',
          expectedMountSource: null,
          enabled,
          published: true,
          availability: 'available',
          availabilityCheckedAt: null,
        });
      }),
    );
    const toggle = within(row('Music')).getByRole('switch', { name: 'Enabled, Music' });
    expect(toggle).toBeChecked();
    await user.click(toggle);
    expect(toggle).not.toBeChecked();
    expect(toggle).toBeEnabled();
    expect(row('Music')).toHaveTextContent('Disabled');
    expect(within(row('Music')).getByTestId('enabled-status')).toBeEmptyDOMElement();
    await user.click(toggle);
    await user.click(toggle);
    await user.click(toggle);
    expect(toggle).toBeChecked();
    release();
    await waitFor(() => expect(within(row('Music')).getByTestId('enabled-status')).toHaveTextContent('Music'));
    expect(asked).toEqual([false, true]);
    expect(toggle).toBeChecked();
  });

  // Verifies: FR-APP-006 (a refusal goes back to what the server took last, not to the first state)
  it('LB-10 goes back to the last confirmed value when the second press is refused', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => (release = resolve));
    let count = 0;
    server.use(
      http.patch('*/libraries/:libraryId', async () => {
        count += 1;
        if (count > 1) return HttpResponse.json({ error: { code: 'internal_error', message: 'Broken.' } }, { status: 500 });
        await gate;
        return undefined;
      }),
    );
    const toggle = within(row('Music')).getByRole('switch', { name: 'Enabled, Music' });
    await user.click(toggle);
    await user.click(toggle);
    release();
    expect(await within(detail('Music')).findByRole('alert')).toBeInTheDocument();
    expect(toggle).not.toBeChecked();
  });

  // Verifies: FR-AUDIO-012 (library_in_use), FR-APP-006 (the switch goes back)
  it('E5 goes back to the old value and shows the in-use alert on the row, then Try again succeeds', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    controls.setLibraryInUse(LIBRARY_IDS.musicLibrary, true);
    await user.click(within(row('Music')).getByRole('switch', { name: 'Enabled, Music' }));
    const alert = await within(detail('Music')).findByRole('alert');
    expect(alert).toHaveTextContent("Music is used by playback, so it can't be changed or deleted now.");
    expect(alert).toHaveTextContent('Stop the playback that uses Music');
    expect(within(detail('Music')).getByRole('link', { name: 'Open playback' })).toHaveAttribute(
      'href',
      '/playback',
    );
    expect(within(row('Music')).getByRole('switch', { name: 'Enabled, Music' })).toBeChecked();
    controls.setLibraryInUse(LIBRARY_IDS.musicLibrary, false);
    await user.click(within(detail('Music')).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(row('Music')).toHaveTextContent('Disabled'));
    expect(within(await list()).queryByRole('alert')).toBeNull();
    expect(within(row('Music')).getByRole('switch', { name: 'Enabled, Music' })).not.toBeChecked();
    // Verifies: BUG-056 (announced only: hidden live region, nothing visible in the cell)
    const status = await within(row('Music')).findByText('Music is now disabled. Users no longer see it.');
    expect(status).toHaveAttribute('role', 'status');
    expect(status.className).toMatch(/visuallyHidden/);
    expect(within(row('Music')).getAllByRole('status')).toHaveLength(1);
  });

  // Verifies: FR-AUDIO-012 (library_in_use names the affected sessions; D-207 `details.sessionIds`)
  it('E5 names every blocking session that is still running and links it to its session view', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    const running = controls.startRoomPlayback(MOCK_IDS.kitchenRoom);
    const ended = '0193a5f2-7c1e-7000-8000-00000000dead';    server.use(
      http.delete('*/libraries/:libraryId', () =>
        createErrorResponse('library_in_use', 'In use.', { sessionIds: [running, ended] }),
      ),
    );
    await rowAction(user, 'Music', 'Delete');
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete library Music?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete library' }));
    expect(await within(dialog).findByText(/Music is used by playback/)).toBeInTheDocument();
    const sessions = await within(dialog).findByRole('group', { name: 'Playback that uses Music' });
    // The session the list no longer holds has ended: it is not listed.
    expect(within(sessions).getAllByRole('link')).toHaveLength(1);
    expect(within(sessions).getByRole('link', { name: 'Playback on Kitchen' })).toHaveAttribute(
      'href',
      `/playback/${running}`,
    );
    expect(within(dialog).queryByRole('link', { name: 'Open playback' })).toBeNull();
  });

  // Verifies: FR-APP-002 (live re-read), FR-APP-006 (data changes only after the read)
  it('re-reads on a library event and on resync', async () => {
    renderList();
    await list();
    await live.whenOpen();
    controls.setLibraryEnabledExternally(LIBRARY_IDS.musicLibrary, false);
    expect(row('Music')).not.toHaveTextContent('Disabled');
    live.changed('library');
    await waitFor(() => expect(row('Music')).toHaveTextContent('Disabled'));
    controls.setLibraryEnabledExternally(LIBRARY_IDS.musicLibrary, true);
    await live.resync();
    await waitFor(() => expect(row('Music')).not.toHaveTextContent('Disabled'));
  });

  // Verifies: FR-APP-016 (lyrics from the internet are off until switched on, and the switch says what LRCLIB sees)
  it('switches lyrics from LRCLIB on and sends nothing else', async () => {
    const user = userEvent.setup();
    const sent: unknown[] = [];
    renderList();
    const setting = await screen.findByRole('switch', { name: 'Look up lyrics on the internet' });
    expect(setting).not.toBeChecked();
    expect(screen.getByText(/title, artist and length of the song.*internet address of your home/)).toBeVisible();
    server.use(
      http.put('*/music/settings', async ({ request }) => {
        sent.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await user.click(setting);
    await waitFor(() => expect(sent).toEqual([{ onlineLyrics: true }]));
    expect(setting).toBeChecked();
  });

  // Verifies: NFR-APP-002 (focus never moves from where the user put it; BUG-075)
  it('stops moving focus after a delete once the page has gone', async () => {
    const user = userEvent.setup();
    const page = renderList();
    await list();
    await rowAction(user, 'Music', 'Delete');
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete library Music?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete library' }));
    // Leave the page as soon as the dialog has closed, while its focus loop is still running.
    await waitFor(() => expect(document.querySelector('[role="alertdialog"]')).toBeNull(), { interval: 1 });
    page.unmount();
    render(
      <main>
        <h1>Next page</h1>
        <input aria-label="Next field" />
      </main>,
    );
    const field = screen.getByRole('textbox', { name: 'Next field' });
    field.focus();
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(field).toHaveFocus();
  });
});
