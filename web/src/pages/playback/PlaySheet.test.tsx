import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { focusByLabelWhenSettled } from './PlaySheet';
import { rememberPlay } from './playMemory';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { latestLocation, mockServerLifecycle, renderPage, type PageRoutes } from '../../test/mockApp';
import { RoomDetailPage } from '../rooms/RoomDetailPage';
import { SpeakerGroupDetailPage } from '../speaker-groups/SpeakerGroupDetailPage';
import { SpeakerDetailPage } from '../speakers/SpeakerDetailPage';
import { SpeakersPage } from '../speakers/SpeakersPage';
import { PlaybackSessionPage } from './PlaybackSessionPage';

const { server, store, controls } = mockServerLifecycle('playback');

const live = createStreamEmitter(store);

// A start remembers its source per user and target; one test's memory must not turn the next
// test's "Play on X" into "Play again on X" (FEAT-084.6).
beforeEach(() => window.localStorage.clear());

/** The router's current path. */
function path(): string {
  return latestLocation().pathname;
}

// The sheet is a route over its target's detail page (`/<kind>/:id/play`); a list row's Play
// navigates there, so a test that starts on a list renders the list and the detail page.
const ROOM_SHEET: PageRoutes = { '/rooms/:roomId/play?': <RoomDetailPage /> };
const SPEAKER_SHEET: PageRoutes = { '/speakers/:speakerId/play?': <SpeakerDetailPage /> };
const GROUP_SHEET: PageRoutes = { '/speaker-groups/:speakerGroupId/play?': <SpeakerGroupDetailPage /> };
const SPEAKERS: PageRoutes = { '/speakers': <SpeakersPage />, ...SPEAKER_SHEET };

function renderAt(at: string, routes: PageRoutes, scenario: MockScenarioName = 'playback') {
  store.reset(scenario);
  return renderPage(at, routes, { track: true });
}

async function openSheet(name: string) {
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: new RegExp(`^Play (on|here:) ${name}$`) }));
  const dialog = await screen.findByRole('dialog', { name: `Play on ${name}` });
  // The sheet reads the target fresh; the source choice appears with the data (SP-5).
  await within(dialog).findByRole('radiogroup', { name: 'Source' });
  return { user, dialog };
}

/** The sheet of the Weekend group by its link: its Play is disabled while a member is busy (A5.7). */
async function openWeekendSheet() {
  renderAt(`/speaker-groups/${MOCK_IDS.weekendSpeakerGroup}/play`, GROUP_SHEET);
  const dialog = await screen.findByRole('dialog', { name: 'Play on Weekend' });
  await within(dialog).findByRole('radiogroup', { name: 'Source' });
  return { user: userEvent.setup(), dialog };
}

function startButton(dialog: HTMLElement, name = 'Start playback') {
  return within(dialog).getByRole('button', { name });
}

const SESSION_PATH = /^\/playback\/[0-9a-f-]{36}$/;

describe('C5.4 Play entry points', { timeout: 20_000 }, () => {

  // Verifies: FR-PERM-004 (Hidden item looks absent)
  it('SP-1, SP-2 a room: the origin opens its playback, an empty room says so, a hidden one is absent', async () => {
    const patio = renderAt(`/rooms/${MOCK_IDS.patioRoom}`, ROOM_SHEET);
    expect(await screen.findByRole('button', { name: 'Play here: Patio' })).not.toHaveAttribute('aria-disabled');
    patio.unmount();
    // The Kitchen room is the origin of its session: its playback in place of Play.
    const kitchen = renderAt(`/rooms/${MOCK_IDS.kitchenRoom}`, ROOM_SHEET);
    const own = await screen.findAllByRole('link', { name: /playback/i });
    expect(own.map((link) => link.getAttribute('href'))).toContain(`/playback/${MOCK_IDS.kitchenSession}`);
    expect(screen.queryByRole('button', { name: 'Play here: Kitchen' })).toBeNull();
    kitchen.unmount();
    const study = renderAt(`/rooms/${MOCK_IDS.studyRoom}`, ROOM_SHEET);
    expect(await screen.findByText('No speakers yet')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Play here: Study' })).toBeNull();
    study.unmount();
    // Anna has no right on the Living room: no page and no control (FR-PERM-004).
    renderAt(`/rooms/${MOCK_IDS.livingRoom}`, ROOM_SHEET);
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Play here: Living room' })).toBeNull();
  });

  // Verifies: FR-PLAY-006 (Empty group)
  it('SP-2 a speaker group: empty and in use by another session give the reason in place of Play', async () => {
    // The group's own page is where its Play stands (no route shows a list of groups any more).
    const party = renderAt(`/speaker-groups/${MOCK_IDS.partySpeakerGroup}`, GROUP_SHEET);
    expect(await screen.findByRole('button', { name: 'Play here: Party' })).not.toHaveAttribute('aria-disabled');
    party.unmount();
    const quiet = renderAt(`/speaker-groups/${MOCK_IDS.quietSpeakerGroup}`, GROUP_SHEET);
    expect(await screen.findByText('No speakers yet')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Play here: Quiet' })).toBeNull();
    quiet.unmount();
    renderAt(`/speaker-groups/${MOCK_IDS.eveningSpeakerGroup}`, GROUP_SHEET);
    expect(await screen.findByText('In use')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Play here: Evening' })).toBeNull();
  });
});

describe('C5.4 play sheet', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-020, FR-APP-017
  it('a folder with folders says so in its line, and a start above the limit is told in a toast', async () => {
    renderAt(`/rooms/${MOCK_IDS.patioRoom}`, ROOM_SHEET, 'libraries-user');
    store.libraries.queueLimit = 2;
    const { user, dialog } = await openSheet('Patio');
    await user.click(await within(dialog).findByRole('button', { name: 'Music' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Open Jazz' }));
    const chosen = within(dialog).getByRole('group', { name: 'Chosen from the library' });
    await waitFor(() => expect(chosen).toHaveTextContent('with all folders inside'), { timeout: 10_000 });
    await user.click(startButton(dialog, 'Play'));
    expect(await screen.findByText('Only the first 5,000 files are in the queue.', {}, { timeout: 10_000 })).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-006 (Some members offline)
  it('SP-7 a room with an offline member names it as skipped, and the start succeeds without it', async () => {
    renderAt(`/rooms/${MOCK_IDS.atticRoom}`, ROOM_SHEET);
    const { user, dialog } = await openSheet('Attic');
    expect(within(dialog).getByText('Plays on 1 speaker: Attic lamp.')).toBeInTheDocument();
    expect(
      within(dialog).getByText("Offline, will be skipped: Attic radio. It won't join later."),
    ).toBeInTheDocument();
    await user.click(startButton(dialog));
    await waitFor(() => expect(path()).toMatch(SESSION_PATH));
  });

  // Verifies: FR-PLAY-005 (Group start with a busy member)
  // Verifies: FR-PLAY-010 (Refused start is shown)
  it('SP-7, E4 a busy member is a hint; the refusal names it and links the visible session', async () => {
    const { user, dialog } = await openWeekendSheet();
    expect(
      within(dialog).getByText(
        'Already playing elsewhere: Kitchen. Starting will be refused until that playback stops.',
      ),
    ).toBeInTheDocument();
    const start = startButton(dialog);
    expect(start).not.toHaveAttribute('aria-disabled');

    await user.click(start);
    expect(
      await within(dialog).findByText(
        'Kitchen is already playing in another session, so nothing was started on Weekend.',
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole('link', { name: 'Open that playback' })).toHaveAttribute(
      'href',
      `/playback/${MOCK_IDS.kitchenSession}`,
    );
    expect(startButton(dialog)).toBeInTheDocument();
    expect(path()).toMatch(/[/]play$/);
  });

  // Verifies: NFR-PLAY-001 (Later prepare fails)
  it('E11 node_refused: one explicit Retry; a second failure keeps the error in the sheet', async () => {
    renderAt('/speakers', SPEAKERS);
    const { user, dialog } = await openSheet('Deck');
    controls.setStartFault('node_refused');
    await user.click(startButton(dialog));
    expect(
      await within(dialog).findByText("Deck couldn't get ready, so nothing was started."),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('Check the speaker and try again.')).toBeInTheDocument();

    await user.click(startButton(dialog, 'Retry'));
    await waitFor(() => expect(startButton(dialog, 'Retry')).not.toHaveAttribute('aria-disabled'));
    expect(within(dialog).getByText("Deck couldn't get ready, so nothing was started.")).toBeInTheDocument();
    expect(path()).toMatch(/[/]play$/);
  });

  // Verifies: NFR-PLAY-001 (Later prepare fails)
  it('E12 node_timeout: Retry sends the same start again and succeeds once the speaker answers', async () => {
    renderAt('/speakers', SPEAKERS);
    const { user, dialog } = await openSheet('Deck');
    controls.setStartFault('node_timeout', { once: true });
    await user.click(startButton(dialog));
    expect(
      await within(dialog).findByText("Deck didn't answer in time, so nothing was started."),
    ).toBeInTheDocument();
    await user.click(startButton(dialog, 'Retry'));
    await waitFor(() => expect(path()).toMatch(SESSION_PATH));
  });

  // Verifies: NFR-APP-002 (FEAT-052: audio_engine_unavailable shows the catalogue text; Retry after the wait)
  it('a start answered 503 audio_engine_unavailable shows message and recovery; Retry waits for Retry-After, then works', async () => {
    renderAt('/speakers', SPEAKERS);
    const { user, dialog } = await openSheet('Deck');
    controls.setFault('/playback/sessions', {
      kind: 'error',
      code: 'audio_engine_unavailable',
      details: { retryAfterSeconds: 1 },
      once: true,
    });
    await user.click(startButton(dialog));
    expect(await within(dialog).findByText("The audio engine isn't ready yet.")).toBeInTheDocument();
    expect(within(dialog).getByText('Wait a moment and try again.')).toBeInTheDocument();
    expect(startButton(dialog, 'Retry')).toHaveAttribute('aria-disabled', 'true');
    await waitFor(() => expect(startButton(dialog, 'Retry')).not.toHaveAttribute('aria-disabled'), {
      timeout: 3000,
    });
    await user.click(startButton(dialog, 'Retry'));
    await waitFor(() => expect(path()).toMatch(SESSION_PATH));
  });

  // Verifies: FR-APP-006 (No premature navigation)
  it('SP-11 Starting: the button is not activatable, Close and Escape are inert, nothing moves until 201', async () => {
    renderAt('/speakers', SPEAKERS);
    const { user, dialog } = await openSheet('Deck');
    controls.setDelayMs(800);
    await user.click(startButton(dialog));
    const pending = await within(dialog).findByRole('button', { name: 'Starting...' });
    expect(pending).toHaveAttribute('aria-disabled', 'true');
    expect(within(dialog).getByRole('status')).toHaveTextContent(
      'Preparing the speakers. This can take a few seconds.',
    );
    expect(
      within(dialog).getByText("Starting can't be cancelled. You can stop the playback once it has started."),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Close' })).toBeDisabled();
    expect(within(dialog).getByRole('radio', { name: /Bluetooth/ })).toBeDisabled();
    await user.keyboard('{Escape}');
    expect(screen.getByRole('dialog', { name: 'Play on Deck' })).toBeInTheDocument();
    expect(path()).toBe(`/speakers/${MOCK_IDS.deckSpeaker}/play`);
    await waitFor(() => expect(path()).toMatch(SESSION_PATH), { timeout: 5000 });
  });
});

describe('C5.4 play sheet live updates', { timeout: 20_000 }, () => {

  // Verifies: FR-PLAY-006 (No member online)
  it('SP-8 the last online member going offline disables Start with the reason', async () => {
    renderAt(`/speaker-groups/${MOCK_IDS.gardenSpeakerGroup}`, GROUP_SHEET);
    const { user, dialog } = await openSheet('Garden');
    await live.whenOpen();
    controls.setSpeakerOnline(MOCK_IDS.atticLampSpeaker, false);
    expect(await within(dialog).findByText('None of the speakers in Garden is online.')).toBeInTheDocument();
    const start = startButton(dialog);
    expect(start).toHaveAttribute('aria-disabled', 'true');
    expect(start).toHaveAccessibleDescription('None of the speakers in Garden is online.');
    await user.click(start);
    expect(path()).toMatch(/[/]play$/);
  });
});

describe('C5.4b play sheet routes', { timeout: 20_000 }, () => {

  // Verifies: FR-PLAY-001 (No right means not found)
  it.each([
    ['/speakers/0193a5f2-7c1e-7000-8000-0000000009ff/play'],
    [`/rooms/${MOCK_IDS.livingRoom}/play`],
    ['/speaker-groups/0193a5f2-7c1e-7000-8000-0000000009ff/play'],
  ])('E9 a hidden or missing target (%s) shows Page not found and no sheet', async (at) => {
    renderAt(at, { ...SPEAKER_SHEET, ...ROOM_SHEET, ...GROUP_SHEET });
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // start-playback E13 (no requirement scenario names an unanswered start).
  it('E13 no answer: a session started meanwhile is opened with the note Playback did start.', async () => {
    // It checks the session view it lands on, so that page is rendered too.
    renderAt(`/rooms/${MOCK_IDS.patioRoom}/play`, { ...ROOM_SHEET, '/playback/:sessionId': <PlaybackSessionPage /> });
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' });
    await within(dialog).findByRole('radiogroup', { name: 'Source' });
    server.use(
      http.post('*/playback/sessions', () => {
        controls.startRoomPlayback(MOCK_IDS.patioRoom);
        return HttpResponse.error();
      }),
    );
    await userEvent.setup().click(startButton(dialog));
    await waitFor(() => expect(path()).toMatch(SESSION_PATH));
    expect(await screen.findByRole('heading', { level: 1, name: 'Playback on Patio' })).toBeInTheDocument();
    const note = await screen.findByText('Playback did start.');
    expect(note.closest('[role="status"]')).not.toBeNull();
  });

  // start-playback E13 (no requirement scenario names an unanswered start).
  it('E13 no answer, target busy: the E4 wording without a session link, Start stays in the sheet', async () => {
    renderAt(`/rooms/${MOCK_IDS.patioRoom}/play`, ROOM_SHEET);
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' });
    await within(dialog).findByRole('radiogroup', { name: 'Source' });
    server.use(
      http.post('*/playback/sessions', () => {
        // Another session (Party: Deck) took a Patio member meanwhile; no session of Patio is listed.
        controls.startSpeakerGroupPlayback(MOCK_IDS.partySpeakerGroup);
        return HttpResponse.error();
      }),
      http.get('*/playback/sessions', () => HttpResponse.json({ items: [] })),
    );
    await userEvent.setup().click(startButton(dialog));
    expect(
      await within(dialog).findByText(
        'Deck is already playing in another session, so nothing was started on Patio.',
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText('Stop that playback first, or ask the person who started it.'),
    ).toBeInTheDocument();
    expect(within(dialog).queryByRole('link', { name: 'Open that playback' })).toBeNull();
    expect(path()).toBe(`/rooms/${MOCK_IDS.patioRoom}/play`);
  });

  // start-playback E13 (no requirement scenario names an unanswered start).
  it('E13 no answer, no session: the error stays and Start returns only after the check answered', async () => {
    renderAt(`/rooms/${MOCK_IDS.patioRoom}/play`, ROOM_SHEET);
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' });
    await within(dialog).findByRole('radiogroup', { name: 'Source' });
    server.use(
      http.post('*/playback/sessions', () => HttpResponse.error()),
      http.get('*/playback/sessions', async () => {
        await new Promise((resolve) => setTimeout(resolve, 600));
        return HttpResponse.json({ items: [] });
      }),
    );
    await userEvent.setup().click(startButton(dialog));
    expect(
      await within(dialog).findByText(
        "Can't reach the motif server, so it is not clear whether playback started.",
      ),
    ).toBeInTheDocument();
    // The wireframe's body on the danger alert; no separate checking line.
    expect(
      within(dialog).getByText('The sheet checks again as soon as the server answers.'),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText('Checking whether playback started.')).toBeNull();
    // Not instantly re-enabled while the sessions are checked.
    expect(startButton(dialog)).toHaveAttribute('aria-disabled', 'true');
    const retry = await within(dialog).findByText('Playback did not start. You can try again.');
    // The danger alert is replaced by an info alert.
    expect(retry.closest('[role="status"]')).not.toBeNull();
    expect(
      within(dialog).queryByText(
        "Can't reach the motif server, so it is not clear whether playback started.",
      ),
    ).toBeNull();
    expect(within(dialog).queryByRole('alert')).toBeNull();
    await waitFor(() => expect(startButton(dialog)).not.toHaveAttribute('aria-disabled'));
    expect(path()).toBe(`/rooms/${MOCK_IDS.patioRoom}/play`);
  });
});

describe('FEAT-084.4 focusStart', { timeout: 20_000 }, () => {
  // Verifies: FR-PLAY-001, NFR-APP-002
  it('a sheet opened with focusStart focuses Start once the libraries have settled; without it, the source', async () => {
    store.reset('playback');
    // Play again exists only for a room with a remembered source.
    rememberPlay(MOCK_IDS.annaUser, { kind: 'room', id: MOCK_IDS.patioRoom }, {
      source: 'bluetooth', name: 'Phone', savedAt: '2026-01-01T00:00:00.000Z',
    });
    const view = renderPage(`/rooms/${MOCK_IDS.patioRoom}/play`, ROOM_SHEET, {
      entries: [
        { pathname: `/rooms/${MOCK_IDS.patioRoom}/play`, state: { playSheetFrom: '/rooms', focusStart: true } },
      ],
    });
    const dialog = await screen.findByRole('dialog', { name: 'Play on Patio' });
    await within(dialog).findByRole('radiogroup', { name: 'Source' });
    await waitFor(() => expect(startButton(dialog)).toHaveFocus());
    view.unmount();
    window.localStorage.clear();

    renderAt(`/rooms/${MOCK_IDS.patioRoom}/play`, ROOM_SHEET);
    const plain = await screen.findByRole('dialog', { name: 'Play on Patio' });
    await within(plain).findByRole('radiogroup', { name: 'Source' });
    await waitFor(() => expect(within(plain).getByRole('radio', { name: /Bluetooth/ })).toHaveFocus());
  });
});

describe('FEAT-084.7 focus helper', () => {
  function page() {
    document.body.innerHTML = '<main><h1 tabindex="-1">Rooms</h1><input aria-label="Search" /></main>';
    return {
      heading: document.querySelector<HTMLElement>('h1')!,
      search: document.querySelector<HTMLInputElement>('input')!,
    };
  }
  const addControl = (label: string) => {
    const button = document.createElement('button');
    button.setAttribute('aria-label', label);
    document.querySelector('main')!.append(button);
    return button;
  };

  // Verifies: NFR-APP-002 (focus never moves from where the user put it)
  it('D-4 focuses the control once it shows, and the heading when it never does', async () => {
    const { heading } = page();
    focusByLabelWhenSettled('Stop playback on Patio', { tries: 10, interval: 10, wait: true, inMain: true });
    const stop = addControl('Stop playback on Patio');
    await waitFor(() => expect(stop).toHaveFocus());

    page();
    focusByLabelWhenSettled('Never there', { tries: 3, interval: 10, wait: true, inMain: true });
    await waitFor(() => expect(document.querySelector('h1')).toHaveFocus());
    expect(heading).not.toHaveFocus();
  });
});
