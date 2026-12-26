import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { components } from '../../api';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { createAppIntl } from '../../i18n';
import { speakerGroupDeletionDescription } from './SpeakerGroupDelete';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerGroupDetailPage } from './SpeakerGroupDetailPage';

type SpeakerGroup = components['schemas']['SpeakerGroup'];

const { store } = mockServerLifecycle('speaker-groups');

const live = createStreamEmitter(store);
const PARTY = MOCK_IDS.partySpeakerGroup;
const GARDEN = MOCK_IDS.gardenSpeakerGroup;

function renderDetail(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  return renderPage(path, { '/speaker-groups/:speakerGroupId/play?': <SpeakerGroupDetailPage /> }, { shellLiveViews: true });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

async function openDialog(buttonName: string) {
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: buttonName }));
  return { user, dialog: await screen.findByRole('alertdialog') };
}

describe('C4.9 speaker group details', { timeout: 20_000 }, () => {

  // Verifies: FR-GRP-002 (Manage holder clears a description)
  it('SG-6 clears the description (sent as null) and sends nothing when nothing changed', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${GARDEN}`);
    await heading('Garden');
    let { user, dialog } = await openDialog('Edit details');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(screen.queryByText(/saved\.$/)).not.toBeInTheDocument();
    expect(screen.getByText('Everything outdoors and in the attic')).toBeInTheDocument();
    ({ user, dialog } = await openDialog('Edit details'));
    await user.clear(within(dialog).getByRole('textbox', { name: 'Description' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Details of Garden saved.')).toBeInTheDocument();
    expect(screen.queryByText('Everything outdoors and in the attic')).toBeNull();
  });

  // Verifies: FR-GRP-002, DR-GRP-001 (Edit details sends a chosen symbol only; the page shows it)
  it('chooses a symbol for the group in Edit details', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${PARTY}`);
    await heading('Party');
    const { user, dialog } = await openDialog('Edit details');
    expect(within(dialog).getByRole('radiogroup', { name: 'Symbol' })).toHaveAccessibleDescription('Suggested from the name: Music.');
    await user.click(within(dialog).getByRole('radio', { name: 'Flame' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Details of Party saved.')).toBeInTheDocument();
    expect(store.speakerGroups.find((group) => group.id === PARTY)?.symbol).toBe('flame');
    await waitFor(() => expect(document.querySelector('[data-symbol="flame"]')).not.toBeNull());
  });

  // Verifies: FR-GRP-003 (Group deletion stops its playback first; Deleting a group preserves playback targeting a room)
  it('SG-7 words the text for playback of the group, another origin and busy speakers', () => {
    const base: SpeakerGroup = {
      id: PARTY,
      name: 'Party',
      description: null,
      members: [
        { id: MOCK_IDS.deckSpeaker, name: 'Deck', online: true },
        { id: MOCK_IDS.atticRadioSpeaker, name: 'Attic radio', online: false },
      ],
      playback: { state: 'playing', origin: { kind: 'speakerGroup', id: PARTY } },
      rights: { use: true, manage: true },
    };
    const own = speakerGroupDeletionDescription(createAppIntl('en'), base);
    expect(own).toContain('Party is playing. Its playback will be stopped, then the speaker group will be deleted.');
    expect(own).toContain("Attic radio is offline, so motif can't confirm that it stopped.");
    expect(speakerGroupDeletionDescription(createAppIntl('en'), base, ['Kitchen', 'Study'])).toMatch(
      /^Party is playing together with Kitchen and Study\. The playback will be stopped everywhere, then the speaker group will be deleted\./,
    );
    expect(
      speakerGroupDeletionDescription(createAppIntl('en'), {
        ...base,
        playback: { state: 'playing', origin: { kind: 'speakerGroup', id: GARDEN } },
      }),
    ).toContain('Playback that was started on another speaker group is not stopped.');
    const other = speakerGroupDeletionDescription(createAppIntl('en'), {
      ...base,
      playback: { state: 'playing', origin: { kind: 'room', id: MOCK_IDS.kitchenRoom } },
    });
    expect(other).toContain('Playback that was started on a room or a speaker is not stopped.');
    expect(other).not.toContain('is playing.');
    const busy = speakerGroupDeletionDescription(createAppIntl('en'), { ...base, playback: { state: 'busy' } });
    expect(busy).toContain('Playback that was started elsewhere on its speakers is not stopped.');
  });

  // Verifies: FR-GRP-004 (A playing group's membership cannot be edited)
  it('refuses membership changes while the group plays, through the shared members section', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${GARDEN}`);
    await heading('Garden');
    const add = await screen.findByRole('button', { name: 'Add speakers' });
    expect(add).toHaveAttribute('aria-disabled', 'true');
    expect(add).toHaveAccessibleDescription("Speakers can't change while Garden is playing.");
  });

  // Verifies: FR-GRP-005 (Missing right on one speaker refuses the whole change)
  it('refuses the whole addition when Manage on one chosen speaker is missing', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${PARTY}`);
    await heading('Party');
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Add speakers' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('checkbox', { name: /Living room left/ }));
    await user.click(within(dialog).getByRole('checkbox', { name: /Attic radio/ }));
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [
      { itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: false },
      { itemId: MOCK_IDS.atticRadioSpeaker, manage: true },
      { itemId: MOCK_IDS.deckSpeaker, manage: true },
      { itemId: MOCK_IDS.atticLampSpeaker, manage: true },
    ]);
    await user.click(within(dialog).getByRole('button', { name: 'Add 2 speakers' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent("You can't change this.");
    const members = store.permissions.findSpeakerGroup(PARTY)?.memberIds;
    expect(members).not.toContain(MOCK_IDS.livingRoomLeftSpeaker);
    expect(members).not.toContain(MOCK_IDS.atticRadioSpeaker);
  });

  // Verifies: FR-PLAY-003 (Removing a member ends the group session)
  it('MB-7 re-reads the group when a member is removed and its session has ended', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${GARDEN}`);
    await heading('Garden');
    await live.whenOpen();
    expect(within(screen.getByRole('main')).getByText('Playing')).toBeInTheDocument();
    store.deleteSpeakerRecord(MOCK_IDS.atticLampSpeaker);
    store.endPlaybackSession(MOCK_IDS.gardenSession);
    live.deleted('speaker', MOCK_IDS.atticLampSpeaker);
    live.changed('speakerGroup', GARDEN);
    live.deleted('playbackSession', MOCK_IDS.gardenSession);
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Attic lamp' })).not.toBeInTheDocument());
    expect(within(screen.getByRole('region', { name: 'Speakers' })).getAllByRole('listitem')).toHaveLength(1);
    await waitFor(() => expect(within(screen.getByRole('main')).queryByText('Playing')).not.toBeInTheDocument());
  });

  // Verifies: FR-GRP-003 (Manage holder deletes a group from Edit details)
  it('deletes the group from the foot of its Edit details', async () => {
    renderDetail('speaker-groups', `/speaker-groups/${PARTY}`);
    await heading('Party');
    const { user, dialog } = await openDialog('Edit details');
    await user.click(within(dialog).getByRole('button', { name: 'Delete speaker group' }));
    const confirmation = await screen.findByRole('alertdialog', { name: 'Delete speaker group Party?' });
    await user.click(within(confirmation).getByRole('button', { name: 'Delete speaker group' }));
    await waitFor(() => expect(store.permissions.findSpeakerGroup(PARTY)).toBeUndefined());
  });
});
