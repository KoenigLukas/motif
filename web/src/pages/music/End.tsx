import { useEffect, useRef } from 'react';
import { useLatest } from '../../hooks/useTimers';
import styles from './Music.module.css';

/** The end of a long list: says so well before the reader gets there, again as long as it stays near. */
export function End({ onReached }: { readonly onReached: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const reached = useLatest(onReached);
  useEffect(() => {
    const element = box.current;
    if (!element || typeof IntersectionObserver !== 'function') return undefined;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry?.isIntersecting) reached.current();
      },
      // A page scrolls inside <main>, a list to choose from inside its pane.
      { root: element.closest('[data-pane-scroll], main'), rootMargin: '1600px 0px' },
    );
    observer.observe(element);
    return () => observer.disconnect();
  });
  return <div ref={box} className={styles.end} aria-hidden="true" />;
}
