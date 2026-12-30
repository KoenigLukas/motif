import { useEffect, useLayoutEffect, useRef } from 'react';
import type { PlaybackSession } from '../../../api';
import { isCalm } from '../../../hooks/useChosenInView';
import { SessionCover } from '../../shared/SessionCover';
import { sessionWave } from '../playbackPresentation';
import { usePullDown } from './usePullDown';
import styles from './CoverDeck.module.css';

/** How long the deck has to rest before the cover in its middle counts as chosen. */
export const DECK_SETTLE_MS = 90;

/**
 * The covers of everything that plays, as a deck to swipe through (phone). Decorative for assistive
 * technology: the place buttons above do the same. Only a scroll that a finger, wheel or pointer began can
 * choose; a scroll the page starts, a resize or a new playback never does. Pulling it down leaves Playing.
 */
export function CoverDeck({
  sessions,
  shown,
  onChoose,
  onLeave,
}: {
  /** In the order of the places. */
  readonly sessions: readonly PlaybackSession[];
  /** The playback shown; after its end it is no longer among `sessions` and stands alone. */
  readonly shown: PlaybackSession;
  readonly onChoose: (sessionId: string) => void;
  readonly onLeave: () => void;
}) {
  const stripRef = useRef<HTMLDivElement>(null);
  const byHand = useRef(false);
  /** What the finger went down on. */
  const touched = useRef<Node | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const placedFor = useRef<string | null>(null);
  const pull = usePullDown({
    limit: 110,
    // A page scrolled down (large text) is scrolled, not left.
    moves: (strip) => ((strip.closest('main')?.scrollTop ?? 0) > 0 ? null : strip.closest<HTMLElement>('[data-player]')),
    fades: true,
    onPulled: onLeave,
  });
  const at = sessions.findIndex((session) => session.id === shown.id);
  const cards = at === -1 ? [shown] : sessions;
  const middle = Math.max(at, 0);
  const count = cards.length;

  // A finger on a card that goes never reports its end: the browser tells it to the card, not to the deck.
  useLayoutEffect(() => {
    if (touched.current === null || touched.current.isConnected) return;
    touched.current = null;
    pull.handlers.onTouchCancel();
  });

  // The shown cover stands in the middle: at once when the deck appears or changes, else it glides there.
  useLayoutEffect(() => {
    const strip = stripRef.current;
    const card = strip?.children[middle] as HTMLElement | undefined;
    if (!strip || !card) return undefined;
    const place = (behavior: ScrollBehavior) => {
      const left = card.offsetLeft - (strip.clientWidth - card.offsetWidth) / 2;
      if (Math.abs(strip.scrollLeft - left) < 2) return;
      if (behavior === 'smooth') strip.scrollTo({ left, behavior });
      else strip.scrollLeft = left;
    };
    const isMove = placedFor.current !== null && placedFor.current !== `${count}/${middle}`;
    const sameDeck = placedFor.current?.startsWith(`${count}/`) === true;
    placedFor.current = `${count}/${middle}`;
    if (touched.current === null) {
      byHand.current = false;
      place(isMove && sameDeck && !isCalm() ? 'smooth' : 'instant');
    }
    if (typeof ResizeObserver !== 'function') return undefined;
    let width = strip.clientWidth;
    let height = strip.clientHeight;
    const observer = new ResizeObserver(() => {
      if (strip.clientWidth === width && strip.clientHeight === height) return;
      width = strip.clientWidth;
      height = strip.clientHeight;
      byHand.current = false;
      place('instant');
    });
    observer.observe(strip);
    return () => observer.disconnect();
  }, [middle, count]);

  useEffect(() => () => window.clearTimeout(timer.current), []);

  const settle = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      const strip = stripRef.current;
      if (!strip || touched.current !== null || !byHand.current) return;
      const centre = strip.scrollLeft + strip.clientWidth / 2;
      const distance = (card: HTMLElement) => Math.abs(card.offsetLeft + card.offsetWidth / 2 - centre);
      const nearest = ([...strip.children] as HTMLElement[]).reduce((best, card) =>
        distance(card) < distance(best) ? card : best,
      );
      const id = nearest.dataset.card;
      // Nothing new in the middle: a busy browser may deliver the scroll of the swipe only later, so the
      // hand keeps its claim until it chooses or the page places the strip itself.
      if (id === undefined || id === shown.id) return;
      byHand.current = false;
      onChoose(id);
    }, DECK_SETTLE_MS);
  };
  const takeInHand = () => {
    byHand.current = true;
  };

  return (
    <div className={styles.deck}>
      <div
        ref={stripRef}
        className={styles.strip}
        aria-hidden="true"
        // Chromium gives a scroll box without a control in it a tab stop; the place buttons are the way.
        tabIndex={-1}
        data-cover-deck=""
        onScroll={settle}
        onWheel={() => {
          takeInHand();
          settle();
        }}
        {...pull.handlers}
        onTouchStart={(event) => {
          touched.current = event.target as Node;
          takeInHand();
          pull.handlers.onTouchStart(event);
        }}
        onTouchEnd={() => {
          touched.current = null;
          pull.handlers.onTouchEnd();
          settle();
        }}
        onTouchCancel={() => {
          touched.current = null;
          pull.handlers.onTouchCancel();
          settle();
        }}
      >
        {cards.map((session, index) => (
          <div
            key={session.id}
            className={styles.card}
            data-card={session.id}
            data-middle={index === middle || undefined}
            data-rests={sessionWave(session) === 'moving' && at !== -1 ? undefined : ''}
            data-spotify={session.source.kind === 'spotify' || undefined}
          >
            {/* Only the card in the middle moves. */}
            {Math.abs(index - middle) <= 1 ? (
              <SessionCover
                // A cover from Spotify is never cut by the edge of the screen: only the middle card draws it.
                session={session.source.kind === 'spotify' && index !== middle ? undefined : session}
                placeId={session.origin.id}
                moving={index === middle && at !== -1 && sessionWave(session) === 'moving'}
                className={styles.cover}
                full
              />
            ) : null}
          </div>
        ))}
      </div>
    </div>
  );
}
