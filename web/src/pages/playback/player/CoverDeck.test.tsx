import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../../../api';
import { DECK_WAITING_SESSION, GARDEN_PLAYBACK_SESSION, KITCHEN_PLAYBACK_SESSION } from '../../../mock/scenarios';
import { useLayoutEffect, useState } from 'react';
import { mockServerLifecycle, renderPage, WAIT } from '../../../test/mockApp';
import { touch } from '../../../test/touch';
import { CoverDeck, DECK_SETTLE_MS } from './CoverDeck';

mockServerLifecycle('playback');

let play: (sessions: readonly PlaybackSession[]) => void = () => undefined;
const onChoose = vi.fn();

function Playing() {
  const [sessions, setSessions] = useState<readonly PlaybackSession[]>([KITCHEN_PLAYBACK_SESSION, GARDEN_PLAYBACK_SESSION, DECK_WAITING_SESSION]);
  useLayoutEffect(() => {
    play = (next) => act(() => setSessions(next));
  }, []);
  return (
    <div data-player="" data-testid="player">
      <CoverDeck sessions={sessions} shown={GARDEN_PLAYBACK_SESSION} onChoose={onChoose} onLeave={() => undefined} />
    </div>
  );
}

describe('CoverDeck', () => {
  // Verifies: NFR-APP-002
  it('moves the hills of the card in the middle only, though every card plays', async () => {
    renderPage('/x', { '/x': <Playing /> });
    const player = await screen.findByTestId('player', undefined, WAIT);
    play(
      [KITCHEN_PLAYBACK_SESSION, GARDEN_PLAYBACK_SESSION, DECK_WAITING_SESSION].map(
        (session): PlaybackSession => ({ ...session, lifecycle: 'active', sourceStatus: 'connected', bluetoothTrack: undefined }),
      ),
    );
    await waitFor(() => expect(player.querySelectorAll('[data-place-hills]')).toHaveLength(3), WAIT);
    const moving = [...player.querySelectorAll('[data-card]')].filter((card) => card.querySelector('[data-place-hills][data-active]'));
    expect(moving.map((card) => card.getAttribute('data-card'))).toEqual([GARDEN_PLAYBACK_SESSION.id]);
  });

  // Verifies: FR-APP-016, NFR-APP-002
  it('forgets the finger on a card that goes, puts the page back and can be swiped again', async () => {
    renderPage('/x', { '/x': <Playing /> });
    const player = await screen.findByTestId('player', undefined, WAIT);
    const deck = player.querySelector('[data-cover-deck]')!;
    const card = deck.querySelector(`[data-card="${DECK_WAITING_SESSION.id}"] *`)!;
    touch(card, 'touchStart', { y: 100 });
    touch(card, 'touchMove', { y: 180 });
    expect(player.style.translate).toBe('0px 80px');
    play([KITCHEN_PLAYBACK_SESSION, GARDEN_PLAYBACK_SESSION]);
    // The browser tells the end of the touch to the card, which is no longer in the page.
    touch(card, 'touchEnd');
    expect(player.style.translate).toBe('');

    // Without a layout the first cover counts as the one in the middle.
    fireEvent.wheel(deck);
    fireEvent.scroll(deck);
    await waitFor(() => expect(onChoose).toHaveBeenCalledWith(KITCHEN_PLAYBACK_SESSION.id));
  });

  // Verifies: NFR-APP-002
  it('chooses the cover a swipe brings even when the strip moves only after the deck seemed to rest', async () => {
    onChoose.mockClear();
    renderPage('/x', { '/x': <Playing /> });
    const player = await screen.findByTestId('player', undefined, WAIT);
    const deck = player.querySelector<HTMLElement>('[data-cover-deck]')!;
    // jsdom has no layout: three covers of 100 px side by side, the one of Garden (the second) in the middle.
    Object.defineProperty(deck, 'clientWidth', { value: 100 });
    [...deck.children].forEach((card, index) => {
      Object.defineProperties(card, { offsetLeft: { value: index * 100 }, offsetWidth: { value: 100 } });
    });
    deck.scrollLeft = 100;
    const rest = () => act(() => new Promise<void>((resolve) => window.setTimeout(resolve, DECK_SETTLE_MS * 2)));
    touch(deck, 'touchStart', { y: 100 });
    touch(deck, 'touchEnd');
    await rest();
    expect(onChoose).not.toHaveBeenCalled();
    // A busy browser delivers the scroll of the swipe only now.
    deck.scrollLeft = 0;
    fireEvent.scroll(deck);
    await rest();
    expect(onChoose).toHaveBeenCalledWith(KITCHEN_PLAYBACK_SESSION.id);
  });
});
