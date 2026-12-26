import { useRef } from 'react';
import { Link as RacLink } from 'react-aria-components';
import { useChosenInView } from '../hooks/useChosenInView';
import { CountBadge } from './Badge';
import { joinClasses } from './classNames';
import styles from './TabBar.module.css';

export interface TabBarItem {
  href: string;
  label: string;
  /** Marks the tab of the current page; sets aria-current="page". */
  isCurrent?: boolean;
  /** What waits there, as a gem with a number; nothing is drawn for 0. */
  badge?: {
    count: number;
    /** Read after the number, for example "waiting". */
    label: string;
  };
}

export interface TabBarProps {
  /** Landmark name, for example "Administration" (A12). */
  label: string;
  items: readonly TabBarItem[];
  className?: string;
}

/** The areas of a section as links in one row, at every width. A narrow row scrolls sideways and keeps the current tab in view. */
export function TabBar({ label, items, className }: TabBarProps) {
  const row = useRef<HTMLUListElement>(null);
  const key = items.map((item) => `${item.href} ${item.isCurrent === true} ${item.badge?.count ?? 0}`).join();
  useChosenInView(row, '[aria-current]', key);
  return (
    <nav aria-label={label} className={joinClasses(styles.bar, className)}>
      <ul ref={row} className={styles.tabs}>
        {items.map((item) => (
          <li key={item.href}>
            <RacLink href={item.href} aria-current={item.isCurrent ? 'page' : undefined} className={styles.tab}>
              <span>{item.label}</span>
              {item.badge ? <CountBadge count={item.badge.count} srLabel={item.badge.label} className={styles.badge} /> : null}
            </RacLink>
          </li>
        ))}
      </ul>
    </nav>
  );
}
