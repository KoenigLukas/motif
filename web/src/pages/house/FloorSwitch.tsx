import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { Radio, RadioGroup } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { SoundWave } from '../../components';
import styles from './House.module.css';

/** A level of the house in the switch. */
export interface FloorEntry {
  /** As in the address (`floorKey`). */
  readonly key: string;
  readonly name: string;
  /** The playback that is heard there. */
  readonly music: { readonly seed: string; readonly wave: 'moving' | 'still' | 'flat' } | null;
}

export interface FloorSwitchProps {
  /** The highest first. */
  readonly entries: readonly FloorEntry[];
  readonly value: string;
  readonly onChange: (key: string) => void;
  readonly boxRef: RefObject<HTMLDivElement | null>;
  /** The entry a carried cover is held over. */
  readonly filling: string | null;
  readonly isCarrying: boolean;
}

/** From floor to floor: the highest on top, so the arrow up goes up. */
export function FloorSwitch({ entries, value, onChange, boxRef, filling, isCarrying }: FloorSwitchProps) {
  const intl = useIntl();
  const order = entries.map(({ key }) => key).join();
  // The current floor stays in sight. Under a carried cover nothing moves by itself.
  useLayoutEffect(() => {
    const box = boxRef.current;
    if (!box || isCarrying) return undefined;
    const show = () => {
      const entry = box.querySelector<HTMLElement>('[data-selected]');
      if (entry) box.scrollTop = entry.offsetTop + entry.offsetHeight / 2 - box.clientHeight / 2;
    };
    show();
    if (typeof ResizeObserver !== 'function') return undefined;
    const observer = new ResizeObserver(show);
    observer.observe(box);
    return () => observer.disconnect();
  }, [boxRef, isCarrying, value, order]);
  return (
    <RadioGroup ref={boxRef} className={styles.switch!} orientation="vertical" aria-label={intl.formatMessage({ id: 'house.floors.title' })} value={value} onChange={onChange}>
      {entries.map(({ key, name, music }) => (
        <Radio
          key={key}
          value={key}
          className={styles.switchEntry!}
          data-level={key}
          data-filling={filling === key || undefined}
          aria-label={music ? intl.formatMessage({ id: 'house.floors.playing' }, { name, wave: music.wave }) : name}
        >
          <span className={styles.switchName}>{name}</span>
          {music ? <SoundWave seed={music.seed} state={music.wave} className={styles.switchWave} /> : null}
        </Radio>
      ))}
    </RadioGroup>
  );
}

/** So long is a carried cover held over an entry until the house goes there. The style sheet fills the entry in the same time. */
export const DWELL_MS = 500;
/** So close to its upper or lower end a carried cover scrolls a long switch. */
const EDGE_PX = 22;
const SCROLL_PX = 5;

export interface Dwell {
  readonly filling: string | null;
  /** A cover is carried to a point of the window. True: it is over the switch. */
  readonly carry: (x: number, y: number) => boolean;
  readonly end: () => void;
}

/** Holding a carried cover over an entry of the switch goes to its floor. Holding on goes no further. */
export function useDwell(boxRef: RefObject<HTMLElement | null>, value: string, onArrive: (key: string) => void): Dwell {
  const [filling, setFilling] = useState<string | null>(null);
  const latest = useRef({ value, onArrive });
  useLayoutEffect(() => {
    latest.current = { value, onArrive };
  });
  const over = useRef<string | null>(null);
  const timer = useRef(0);
  const scroller = useRef(0);

  const rest = useCallback((key: string | null) => {
    if (key === over.current) return;
    over.current = key;
    window.clearTimeout(timer.current);
    const isNew = key !== null && key !== latest.current.value;
    setFilling(isNew ? key : null);
    if (!isNew) return;
    timer.current = window.setTimeout(() => {
      setFilling(null);
      latest.current.onArrive(key);
    }, DWELL_MS);
  }, []);

  const end = useCallback(() => {
    window.clearInterval(scroller.current);
    rest(null);
  }, [rest]);
  useEffect(() => end, [end]);

  const carry = useCallback((x: number, y: number): boolean => {
    window.clearInterval(scroller.current);
    const box = boxRef.current;
    const area = box?.getBoundingClientRect();
    if (!box || !area || x < area.left || x > area.right || y < area.top || y > area.bottom) {
      rest(null);
      return false;
    }
    const settle = () => rest(document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-level]')?.dataset.level ?? null);
    const way = y < area.top + EDGE_PX ? -SCROLL_PX : y > area.bottom - EDGE_PX ? SCROLL_PX : 0;
    const scroll = () => {
      const before = box.scrollTop;
      box.scrollTop = before + way;
      return box.scrollTop !== before;
    };
    if (way === 0 || !scroll()) {
      settle();
      return true;
    }
    rest(null);
    scroller.current = window.setInterval(() => {
      if (scroll()) return;
      window.clearInterval(scroller.current);
      settle();
    }, 16);
    return true;
  }, [boxRef, rest]);

  return { filling, carry, end };
}
