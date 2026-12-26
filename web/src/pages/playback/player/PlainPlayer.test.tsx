import { screen, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../../test/mockApp';
import { PlaybackSessionPage } from '../PlaybackSessionPage';

const { server, store } = mockServerLifecycle('playback-bluetooth');

const SESSION = MOCK_IDS.deckSession;
const FORGET = 'The speaker is in the phone\'s list but does not connect? Choose "Forget This Device" there, then connect again.';
const BY_ITSELF = "If nothing happens, tap Deck in the phone's Bluetooth settings.";
const OTHER = 'Another phone can connect there too. It needs the code.';
const BY_HAND = 'On your phone, open Bluetooth settings and connect to Deck.';

async function waitingPanel(): Promise<Element> {
  renderPage(`/playback/${SESSION}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
  await waitFor(() => expect(document.querySelector('[data-region="waiting"]')).not.toBeNull(), WAIT);
  return document.querySelector('[data-region="waiting"]')!;
}

const remember = (speakerId: string, name: string | null) =>
  store.getWorld().rememberPhone(MOCK_IDS.annaUser, speakerId, name);

describe('Waiting panel', () => {
  // Verifies: FR-AUDIO-024
  it.each([
    ['its name', "Anna's iPhone", "Anna's iPhone"],
    ['"your phone" without one', null, 'your phone'],
  ] as const)('says to the starter that motif connects to the remembered phone, by %s', async (_by, name, shown) => {
    remember(MOCK_IDS.deckSpeaker, name);
    const panel = await waitingPanel();
    await waitFor(() => expect(panel).toHaveTextContent(`motif connects to ${shown}. ${BY_ITSELF}`), WAIT);
    expect(panel).toHaveTextContent(OTHER);
    expect(panel).not.toHaveTextContent('Forget This Device');
  });

  // Verifies: FR-AUDIO-024
  it.each([
    ['no phone of theirs on this speaker', false],
    ['a list that cannot be read', true],
  ] as const)('tells the starter to connect from the phone with %s', async (_case, fails) => {
    remember(fails ? MOCK_IDS.deckSpeaker : MOCK_IDS.kitchenSpeaker, "Anna's iPhone");
    let reads = 0;
    if (fails) {
      server.use(
        http.get('*/api/v1/me/bluetooth-phones', () => {
          reads += 1;
          return HttpResponse.error();
        }),
      );
    }
    const panel = await waitingPanel();
    if (fails) await waitFor(() => expect(reads).toBe(1), WAIT);
    expect(panel).toHaveTextContent(BY_HAND);
    expect(panel).toHaveTextContent(FORGET);
    expect(panel).not.toHaveTextContent('motif connects');
  });

  // Verifies: FR-AUDIO-024
  it('tells someone who did not start the playback only whom it waits for', async () => {
    remember(MOCK_IDS.deckSpeaker, "Anna's iPhone");
    store.playback.find(SESSION)!.startedBy = { id: MOCK_IDS.lenaUser, username: 'Lena' };
    const panel = await waitingPanel();
    expect(panel).toHaveTextContent("Waiting for Lena's phone to connect.");
    expect(screen.queryByText(/motif connects|Forget This Device/)).toBeNull();
  });
});
