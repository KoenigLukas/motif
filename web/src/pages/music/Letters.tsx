import { useEffect, useRef, useState, type PointerEvent, type ReactNode } from 'react';
import { ListBox, ListBoxItem } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { callApi, noClient, type MusicLetters } from '../../api';
import { useLatest } from '../../hooks/useTimers';
import { useSession } from '../../session/SessionContext';
import styles from './Letters.module.css';
import { useMusicRead } from './useMusicData';

/** Shorter lists are seen at a glance or two. */
const LONG = 100;

export interface LettersProps {
  readonly list: 'albums' | 'artists' | 'songs';
  /** What the list is sorted by; null for an order without letters. */
  readonly sort: 'title' | 'artist' | 'album' | null;
  /** The entries that are drawn, by their keys, of so many. */
  readonly keys: readonly string[];
  readonly total: number;
  /** Reads the list as far as this. */
  readonly reach: (count: number) => void;
  readonly children: ReactNode;
}

/** A long list with its letters at the side: press one, or slide over them, to jump there. */
export function Letters({ list, sort, keys, total, reach, children }: LettersProps) {
  const box = useRef<HTMLDivElement>(null);
  const jumps = useRef(0);
  const go = (at: number) => {
    const jump = ++jumps.current;
    scrollToEntry(box.current, at, keys[at]!, () => jump === jumps.current);
  };
  const latest = useLatest(go);
  const target = useRef<number | null>(null); // a letter further down than what is drawn
  useEffect(() => {
    if (target.current === null || keys.length <= target.current) return undefined;
    const at = target.current;
    target.current = null;
    // The window of a long list has its new height a moment later.
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => latest.current(at));
    });
    return () => cancelAnimationFrame(frame);
  }, [keys.length, latest]);
  if (sort === null || total < LONG) return <>{children}</>;
  return (
    <div className={styles.beside}>
      <div ref={box} className={styles.list}>{children}</div>
      <Rail
        list={list}
        sort={sort}
        onJump={(at) => {
          target.current = at < keys.length ? null : at;
          if (at < keys.length) go(at);
          else reach(at + 1);
        }}
      />
    </div>
  );
}

/**
 * The entry may not be drawn yet: the distance of two rows says about where it is, and once it is drawn it is put in its
 * place, as names over two lines make some rows higher.
 */
function scrollToEntry(box: HTMLElement | null, at: number, key: string, isLatest: () => boolean, tries = 6) {
  if (!isLatest()) return;
  const main = box?.closest('main');
  const grid = box?.querySelector<HTMLElement>('[role="grid"]');
  if (!main || !grid) return;
  const edge = main.getBoundingClientRect().top + parseFloat(getComputedStyle(main).scrollPaddingTop || '0');
  const topOf = (element: Element) => element.getBoundingClientRect().top;
  const row = grid.querySelector(`[data-key="${CSS.escape(key)}"]`);
  let away: number;
  if (row) {
    away = topOf(row) - edge;
  } else {
    const tops = [...grid.querySelectorAll('[role="row"]')].map(topOf).sort((a, b) => a - b);
    const columns = tops.findIndex((top) => top > tops[0]! + 2);
    if (columns < 1) return;
    away = topOf(grid) + Math.floor(at / columns) * (tops[columns]! - tops[0]!) - edge;
  }
  if (Math.abs(away) < 1) return;
  main.scrollBy({ top: away });
  if (tries > 1) requestAnimationFrame(() => requestAnimationFrame(() => scrollToEntry(box, at, key, isLatest, tries - 1)));
}

function Rail({ list, sort, onJump }: { readonly list: LettersProps['list']; readonly sort: 'title' | 'artist' | 'album'; readonly onJump: (at: number) => void }) {
  const intl = useIntl();
  const { api } = useSession();
  const { state } = useMusicRead<MusicLetters>(`letters:${list}:${sort}`, async (signal) =>
    api ? callApi(() => api.client.GET('/music/letters', { params: { query: { list, sort } }, signal })) : noClient(),
  );
  const held = useRef<readonly { readonly letter: string; readonly end: number }[]>([]);
  const [under, setUnder] = useState<string | null>(null);
  if (state.status !== 'ready' || state.data.items.length < 2) return null;
  const letters = state.data.items;
  // A finger that slides over the letters takes the list along. The letters may move as the page scrolls, so where they
  // were when the finger came down counts.
  const hold = (event: PointerEvent) => {
    held.current = [...event.currentTarget.querySelectorAll<HTMLElement>('[data-letter]')].map((each) => ({ letter: each.dataset.letter!, end: each.getBoundingClientRect().bottom }));
  };
  const slide = (event: PointerEvent) => {
    if (event.buttons === 0) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    const { letter } = held.current.find(({ end }) => event.clientY < end) ?? held.current.at(-1) ?? {};
    const entry = letters.find((each) => each.letter === letter);
    if (!entry || entry.letter === under) return;
    setUnder(entry.letter);
    onJump(entry.at);
  };
  const end = () => setUnder(null);
  return (
    <div className={styles.rail} data-sliding={under ? true : undefined} onPointerDownCapture={hold} onPointerMove={slide} onPointerUp={end} onPointerCancel={end}>
      <ListBox aria-label={intl.formatMessage({ id: 'music.letters' })} className={styles.letters!} items={letters} selectionMode="none" onAction={(key) => onJump(letters.find(({ letter }) => letter === key)?.at ?? 0)}>
        {({ letter }) => (
          <ListBoxItem id={letter} textValue={letter} data-letter={letter} className={styles.letter!}>
            {letter}
          </ListBoxItem>
        )}
      </ListBox>
      {under ? <span className={styles.bubble} aria-hidden="true">{under}</span> : null}
    </div>
  );
}
