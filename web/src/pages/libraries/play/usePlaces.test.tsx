import { screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import type { PlaybackSession } from '../../../api';
import { KITCHEN_PLAYBACK_SESSION, MOCK_IDS, PATIO_FILE_SESSION } from '../../../mock/scenarios';
import { mockServerLifecycle, renderPage, setupUser, WAIT } from '../../../test/mockApp';
import { rememberPlay } from '../../playback/playMemory';
import { forgetLibraryPlace, usePlaces } from '.';
import { storeLibraryPlace } from './placeMemory';

const { store } = mockServerLifecycle('queue', {
  afterEach: () => {
    forgetLibraryPlace();
    localStorage.clear();
  },
});

const GARDEN = { kind: 'speakerGroup', id: MOCK_IDS.gardenSpeakerGroup } as const;

function Probe({ first }: { first: PlaybackSession | null }) {
  const [session, setSession] = useState(first);
  const places = usePlaces(session);
  return (
    <>
      {places.status === 'ready' ? <output aria-label="Place">{places.chosen?.name}</output> : null}
      <button type="button" onClick={() => setSession(KITCHEN_PLAYBACK_SESSION)}>Kitchen plays</button>
      <button type="button" onClick={() => setSession(PATIO_FILE_SESSION)}>Patio plays</button>
      <button type="button" onClick={() => setSession(null)}>Nothing plays</button>
      <button type="button" onClick={places.refresh}>Read again</button>
      <button type="button" onClick={() => places.choose(GARDEN)}>Choose Garden</button>
    </>
  );
}

async function chosenWith(session: PlaybackSession | null) {
  renderPage('/', { '/': <Probe first={session} /> });
  return (await screen.findByRole('status', { name: 'Place' }, WAIT)).textContent;
}

async function chosenAfter(step: string) {
  await setupUser().click(screen.getByRole('button', { name: step }));
  return screen.getByRole('status', { name: 'Place' }).textContent;
}

describe('usePlaces', () => {
  // Verifies: FR-APP-017, FR-PLAY-009
  it('chooses the pick of this tab, the chosen playback, the last play, then the first place that can play', async () => {
    expect(await chosenWith(KITCHEN_PLAYBACK_SESSION)).toBe('Kitchen');
    expect(await chosenAfter('Patio plays')).toBe('Patio');
    // The playback ended: the place stays.
    expect(await chosenAfter('Nothing plays')).toBe('Patio');
    expect(await chosenAfter('Choose Garden')).toBe('Garden');
    expect(await chosenAfter('Kitchen plays')).toBe('Garden');
  });

  // Verifies: FR-PLAY-009
  it('starts with the place played last on this browser', async () => {
    const target = (id: string) => ({ kind: 'room', id }) as const;
    const played = (savedAt: string) => ({ source: 'bluetooth', name: 'Bluetooth', savedAt }) as const;
    rememberPlay(MOCK_IDS.annaUser, target(MOCK_IDS.kitchenRoom), played('2026-12-01T10:00:00Z'));
    rememberPlay(MOCK_IDS.annaUser, target(MOCK_IDS.patioRoom), played('2026-12-02T10:00:00Z'));
    expect(await chosenWith(null)).toBe('Patio');
  });

  // Verifies: FR-PLAY-009
  it('leaves a place without an online speaker as soon as another can play, and then stays', async () => {
    const speakers = Object.entries(MOCK_IDS).flatMap(([name, id]) => (name.endsWith('Speaker') && store.findSpeaker(id) ? [id] : []));
    const online = (...ids: string[]) => speakers.forEach((id) => store.setSpeakerOnline(id, ids.includes(id)));
    const readAgain = () => setupUser().click(screen.getByRole('button', { name: 'Read again' }));
    const shown = () => screen.getByRole('status', { name: 'Place' });
    // Right after a start of the server no speaker has answered yet: the first place in the list.
    online();
    const first = await chosenWith(null);
    expect(first).not.toBe('Patio');
    online(...PATIO_FILE_SESSION.members.map(({ speaker }) => speaker.id));
    await readAgain();
    await waitFor(() => expect(shown()).toHaveTextContent('Patio'), WAIT);
    online(...speakers);
    await readAgain();
    await expect(waitFor(() => expect(shown()).not.toHaveTextContent('Patio'), { timeout: 300 })).rejects.toThrow();
  });

  // Verifies: FR-APP-005
  it('ignores the pick of another user', async () => {
    storeLibraryPlace(MOCK_IDS.lenaUser, { kind: 'room', id: MOCK_IDS.patioRoom });
    expect(await chosenWith(KITCHEN_PLAYBACK_SESSION)).toBe('Kitchen');
  });
});
