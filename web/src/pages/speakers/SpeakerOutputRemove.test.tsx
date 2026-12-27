import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerDetailPage } from './SpeakerDetailPage';

const { server, store, controls } = mockServerLifecycle('speakers');

const live = createStreamEmitter(store);

const DECK = MOCK_IDS.deckSpeaker;
const KITCHEN = MOCK_IDS.kitchenSpeaker;

function renderDetail(scenario: MockScenarioName, id: string, setup?: () => void) {
  store.reset(scenario);
  setup?.();
  return renderPage(`/speakers/${id}`, { '/speakers/:speakerId/play?': <SpeakerDetailPage /> });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

/** The chosen output of the row (up to three outputs are segments). */
function chosenOutput() {
  return within(screen.getByRole('radiogroup', { name: 'Output' })).getByRole('radio', { checked: true });
}

const output = (name: RegExp | string) => screen.getByRole('radio', { name });

async function choose(user: ReturnType<typeof userEvent.setup>, label: string) {
  await user.click(await screen.findByRole('radio', { name: label }));
}

describe('C3.6 output selection', { timeout: 20_000 }, () => {

  // Verifies: FR-PLAY-008 (E8: the server refuses with speaker_not_idle; the select keeps the old value)
  it('shows speaker_not_idle when the speaker started playing after the page was read', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await screen.findByRole('radiogroup', { name: 'Output' });
    // Another session takes the speaker; the page has not heard of it yet.
    const session = store.getPlaybackSessions()[0]!;
    session.members.push({
      speaker: { id: KITCHEN, name: 'Kitchen', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 40,
      outputVolume: 40,
    });
    await choose(user, 'HDMI');
    expect(
      await screen.findByText('The output can only be changed while the speaker is idle.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Stop the playback first.')).toBeInTheDocument();
    expect(chosenOutput()).toHaveAccessibleName(/Analog/);
    expect(store.getSpeakers().find((s) => s.id === KITCHEN)?.selectedOutputId).toBe('analog');
  });

  // Verifies: FR-PLAY-008 (E9: an unlisted output is refused; the list is read again)
  it('reads the list again after output_unknown', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await screen.findByRole('radiogroup', { name: 'Output' });
    controls.setSpeakerOutputs(KITCHEN, [{ id: 'usb-dac', label: 'USB DAC' }], 'usb-dac');
    await choose(user, 'HDMI');
    expect(await screen.findByText('The speaker does not offer that output.')).toBeInTheDocument();
    expect(screen.getByText('Choose an output from the list.')).toBeInTheDocument();
    await waitFor(() => expect(chosenOutput()).toHaveAccessibleName('USB DAC'));
  });

  // Verifies: FR-PLAY-008 (E9: focus that comes back after the re-read landed but before it rendered; BUG-075)
  it('shows the re-read list when focus comes back between the re-read and its render', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await screen.findByRole('radiogroup', { name: 'Output' });
    controls.setSpeakerOutputs(KITCHEN, [{ id: 'usb-dac', label: 'USB DAC' }], 'usb-dac');
    // React Aria returns focus to the button a frame after the list closes. Land that focus after
    // the re-read's promise chain has finished but before React renders its result (a later task).
    const json = Response.prototype.json;
    let armed = true;
    const spy = vi.spyOn(Response.prototype, 'json').mockImplementation(async function (this: Response) {
      const body: unknown = await json.call(this);
      if (armed && JSON.stringify(body).includes('usb-dac')) {
        armed = false;
        let chain = Promise.resolve();
        for (let step = 0; step < 50; step += 1) {
          chain = chain.then(() => undefined);
        }
        void chain.then(() => fireEvent.focusIn(output(/Analog/)));
      }
      return body;
    });
    try {
      await choose(user, 'HDMI');
      expect(await screen.findByText('The speaker does not offer that output.')).toBeInTheDocument();
      await waitFor(() => expect(armed).toBe(false));
      await waitFor(() => expect(chosenOutput()).toHaveAccessibleName('USB DAC'));
    } finally {
      spy.mockRestore();
    }
  });

  // Verifies: FR-PLAY-008 (E9: a focus event while the re-read is in flight must not freeze the old list)
  it('shows the re-read list after output_unknown although the control took focus meanwhile', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await screen.findByRole('radiogroup', { name: 'Output' });
    controls.setSpeakerOutputs(KITCHEN, [{ id: 'usb-dac', label: 'USB DAC' }], 'usb-dac');
    // Hold the re-read until the select has taken focus again (the order that once left Analog shown).
    let release!: () => void;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let reads = 0;
    server.use(
      http.get('*/speakers/:speakerId/outputs', async () => {
        reads += 1;
        await held;
        // Nothing returned: the request falls through to the mock's own handler.
      }),
    );
    await choose(user, 'HDMI');
    expect(await screen.findByText('The speaker does not offer that output.')).toBeInTheDocument();
    await waitFor(() => expect(reads).toBe(1));
    fireEvent.focusIn(output(/Analog/));
    expect(chosenOutput()).toHaveAccessibleName(/Analog/);
    release();
    await waitFor(() => expect(chosenOutput()).toHaveAccessibleName('USB DAC'));
  });

  // Verifies: FR-PLAY-008, NFR-APP-002 (SK-17: a real device is not switched through every output on the way)
  it('arrow keys only move between the outputs; Space and Enter choose', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await screen.findByRole('radiogroup', { name: 'Output' });
    const sent = () => controls.getRequestLog().filter(({ method, path }) => method === 'PUT' && path.endsWith('/outputs')).length;
    const names = screen.getAllByRole('radio').map((radio) => radio.closest('label')!.textContent!);
    expect(names.length).toBeGreaterThan(1);
    act(() => output(/Analog/).focus());
    await user.keyboard('{ArrowRight}');
    expect(output('HDMI')).toHaveFocus();
    await user.keyboard('{ArrowLeft}');
    expect(output(/Analog/)).toHaveFocus();
    await user.keyboard('{ArrowUp}');
    expect(output(names.at(-1)!)).toHaveFocus();
    expect(chosenOutput()).toHaveAccessibleName(/Analog/);
    expect(sent()).toBe(0);

    act(() => output('HDMI').focus());
    await user.keyboard('{Enter}');
    await waitFor(() => expect(chosenOutput()).toHaveAccessibleName('HDMI'));
    expect(sent()).toBe(1);
    act(() => output(/Analog/).focus());
    await user.keyboard(' ');
    await waitFor(() => expect(chosenOutput()).toHaveAccessibleName(/Analog/));
    expect(sent()).toBe(2);
  });

  // Verifies: FR-PLAY-008, FR-APP-006 (D-276: an output on its way is marked busy, no text says it is being saved)
  it('marks the outputs as busy without a word until the server has answered', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    let answer = () => {};
    const held = new Promise<void>((resolve) => (answer = resolve));
    server.use(http.put('*/speakers/*/outputs', () => held, { once: true }));
    await choose(user, 'HDMI');
    const row = screen.getByRole('radiogroup', { name: 'Output' }).closest('li')!;
    await waitFor(() => expect(row.querySelector('[aria-busy="true"]')).not.toBeNull());
    expect(row).not.toHaveTextContent(/saving/i);
    answer();
    await waitFor(() => expect(chosenOutput()).toHaveAccessibleName('HDMI'));
    expect(row.querySelector('[aria-busy="true"]')).toBeNull();
  });

  // Verifies: FR-PLAY-008, FR-APP-003 (Live: a playbackSession event disables the outputs)
  it('disables the outputs when a playback session event shows the speaker is no longer idle', async () => {
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    await live.whenOpen();
    const session = store.getPlaybackSessions()[0]!;
    session.members.push({
      speaker: { id: KITCHEN, name: 'Kitchen', online: true },
      canSetVolume: true,
      status: 'playing',
      individualVolume: 40,
      outputVolume: 40,
    });
    live.changed('playbackSession');
    await waitFor(() => expect(output(/Analog/)).toBeDisabled());
    expect(screen.getByText('The output can only be changed while the speaker is idle. Stop the playback first.')).toBeInTheDocument();
  });
});

describe('C3.6 speaker removal', { timeout: 20_000 }, () => {

  // Verifies: FR-SPKR-007 (SK-21: the text is re-worded from a re-read playback while the dialog is open)
  it('re-words an open confirmation when the speaker stops playing', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', DECK);
    await heading('Deck');
    await live.whenOpen();
    await user.click(await screen.findByRole('button', { name: 'Edit details' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove speaker' }));
    const dialog = await screen.findByRole('alertdialog', { name: /^Remove speaker/ });
    store.endPlaybackSession(MOCK_IDS.deckSession);
    live.changed('playbackSession');
    expect(await within(dialog).findByText(/Deck will be removed from motif and from every room/)).toBeInTheDocument();
  });

  const { deckSpeaker, kitchenSpeaker, livingRoomRightSpeaker, eveningSpeakerGroup } = MOCK_IDS;
  const ownOrigin = { kind: 'speaker', id: deckSpeaker } as const;

  // Verifies: FR-PLAY-013, FR-SPKR-005 (SK-21: the other places are named, a hidden playback names none)
  it.each([
    {
      when: 'on one place',
      scenario: 'speakers-admin',
      origin: ownOrigin,
      members: [deckSpeaker],
      text: 'Deck is playing. Its playback will be stopped, then Deck will be removed.',
    },
    {
      when: 'on several places',
      scenario: 'speakers-admin',
      origin: ownOrigin,
      members: [deckSpeaker, kitchenSpeaker, livingRoomRightSpeaker],
      text: 'Deck is playing together with Kitchen and Living room. The playback will be stopped everywhere, then Deck will be removed.',
    },
    {
      when: 'for an origin hidden from the user',
      scenario: 'speakers-manage',
      origin: { kind: 'speakerGroup', id: eveningSpeakerGroup } as const,
      members: [deckSpeaker, kitchenSpeaker],
      text: 'Any playback on it will be stopped.',
    },
  ] as const)('says what removal stops $when', async ({ scenario, origin, members, text }) => {
    const user = userEvent.setup();
    renderDetail(scenario, DECK, () => {
      store.playback.sessions.splice(0);
      const speakers = members.map((id) => store.findSpeaker(id)!);
      store.playback.create(origin, speakers, [], { startedBy: null, lifecycle: 'active', sourceKind: 'file' });
    });
    await heading('Deck');
    await user.click(await screen.findByRole('button', { name: 'Edit details' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove speaker' }));
    const dialog = await screen.findByRole('alertdialog', { name: /^Remove speaker/ });
    await waitFor(() => expect(dialog).toHaveAccessibleDescription(text));
  });

  // Verifies: FR-PLAY-013, FR-SPKR-005 (SK-21: without the room names the other places are not counted)
  it('names no other places while the room names cannot be read', async () => {
    const user = userEvent.setup();
    server.use(http.get('*/api/v1/speakers', () => HttpResponse.error()));
    renderDetail('speakers-admin', DECK, () => {
      store.playback.sessions.splice(0);
      const speakers = [deckSpeaker, kitchenSpeaker, livingRoomRightSpeaker].map((id) => store.findSpeaker(id)!);
      store.playback.create(ownOrigin, speakers, [], { startedBy: null, lifecycle: 'active', sourceKind: 'file' });
    });
    await heading('Deck');
    await user.click(await screen.findByRole('button', { name: 'Edit details' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove speaker' }));
    const dialog = await screen.findByRole('alertdialog', { name: /^Remove speaker/ });
    await waitFor(() => expect(dialog).toHaveAccessibleDescription('Deck is playing. Its playback will be stopped, then Deck will be removed.'));
  });
});
