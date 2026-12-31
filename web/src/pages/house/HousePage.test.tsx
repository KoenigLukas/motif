import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';

const { server, store } = mockServerLifecycle('rooms');

// jsdom draws nothing, so this is the page of a device without WebGL.
describe('The house without a picture', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-002, NFR-APP-002 (the same places and controls without the picture, by keyboard)
  it('says so and opens every room and speaker from the list, and comes back to the row', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.findSpeaker(MOCK_IDS.deckSpeaker)!.roomId = null;
    renderPage('/house', { '/house': <HousePage /> });
    expect(await screen.findByText('The house cannot be drawn on this device. Its rooms are all here.', undefined, WAIT)).toBeInTheDocument();
    const list = await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    expect(await within(list).findByRole('button', { name: /^Deck/ }, WAIT)).toBeInTheDocument();
    within(list).getByRole('button', { name: /^Study/ }).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('heading', { level: 2, name: 'Study' }, WAIT)).toHaveFocus();
    expect(screen.getByRole('link', { name: 'Open Study' })).toHaveAttribute('href', `/rooms/${MOCK_IDS.studyRoom}`);
    await user.click(screen.getByRole('button', { name: 'Back to the whole house' }));
    expect(await screen.findByRole('button', { name: /^Study/ }, WAIT)).toHaveFocus();
  });

  // Verifies: FR-PLAY-013, NFR-APP-002 (what dragging does in the picture works from a menu too)
  it('moves the music of a room to another one, after a question when other music plays there', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.playback.sessions.splice(0);
    const start = (roomId: string, speakerId: string) =>
      store.playback.create({ kind: 'room', id: roomId }, [store.findSpeaker(speakerId)!], [], { startedBy: null, lifecycle: 'active', sourceKind: 'file' });
    const kept = start(MOCK_IDS.kitchenRoom, MOCK_IDS.kitchenSpeaker);
    const other = start(MOCK_IDS.patioRoom, MOCK_IDS.deckSpeaker);
    renderPage('/house', { '/house': <HousePage /> });
    const list = await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    await user.click(within(list).getByRole('button', { name: /^Kitchen/ }));
    await user.click(await screen.findByRole('button', { name: 'Other room: move the music' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Patio' }));
    const question = await screen.findByRole('alertdialog', { name: 'Move the music to Patio?' }, WAIT);
    await user.click(within(question).getByRole('button', { name: 'Move the music' }));
    expect(await screen.findByText('The music plays in Patio now.', undefined, WAIT)).toBeInTheDocument();
    expect(store.playback.sessions.map(({ id }) => id)).toEqual([kept.id]);
    expect(other.id).not.toBe(kept.id);
    expect(store.playback.sessions[0]!.origin.id).toBe(MOCK_IDS.patioRoom);
  });

  // Verifies: FR-PLAY-013
  it('says that the music plays in both rooms when the first one could not leave', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.playback.sessions.splice(0);
    store.playback.create({ kind: 'room', id: MOCK_IDS.kitchenRoom }, [store.findSpeaker(MOCK_IDS.kitchenSpeaker)!], [], { startedBy: null, lifecycle: 'active', sourceKind: 'file' });
    server.use(http.post('*/api/v1/playback/sessions/:id/targets/remove', () => createErrorResponse('internal_error')));
    renderPage('/house', { '/house': <HousePage /> });
    const list = await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    await user.click(within(list).getByRole('button', { name: /^Kitchen/ }));
    await user.click(await screen.findByRole('button', { name: 'Other room: move the music' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Patio' }));
    expect(await screen.findByText('The music plays in Patio now, and still in Kitchen too.', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-013
  it('names a speaker that did not confirm that it left with the music', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.playback.sessions.splice(0);
    store.playback.create({ kind: 'room', id: MOCK_IDS.kitchenRoom }, [store.findSpeaker(MOCK_IDS.kitchenSpeaker)!], [], { startedBy: null, lifecycle: 'active', sourceKind: 'file' });
    server.use(http.post('*/api/v1/playback/sessions/:id/targets/remove', () => HttpResponse.json({ session: null, members: [{ speakerId: MOCK_IDS.kitchenSpeaker, result: 'unconfirmed' }] })));
    renderPage('/house', { '/house': <HousePage /> });
    const list = await screen.findByRole('list', { name: 'Rooms and speakers' }, WAIT);
    await user.click(within(list).getByRole('button', { name: /^Kitchen/ }));
    await user.click(await screen.findByRole('button', { name: 'Other room: move the music' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Patio' }));
    expect(await screen.findByText(/didn't confirm that it stopped/, undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-APP-018, FR-PERM-004 (an address of something this user does not see says so, until the next choice)
  it.each([
    { kind: 'room', words: 'This room is not here any more, or you may not see it.' },
    { kind: 'speaker', words: 'This speaker is not here any more, or you may not see it.' },
  ])('says that the $kind of an old address is not here', async ({ kind, words }) => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    renderPage(`/house?${kind}=0193a5f2-7c1e-7000-8000-00000000dead`, { '/house': <HousePage /> });
    expect(await screen.findByText(words, undefined, WAIT)).toBeInTheDocument();
    await user.click(within(screen.getByRole('list', { name: 'Rooms and speakers' })).getByRole('button', { name: /^Study/ }));
    await user.click(await screen.findByRole('button', { name: 'Back to the whole house' }, WAIT));
    expect(screen.queryByText(words)).not.toBeInTheDocument();
  });
});
