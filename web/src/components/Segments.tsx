import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Label, Radio, RadioGroup } from 'react-aria-components';
import { useChosenInView } from '../hooks/useChosenInView';
import { joinClasses } from './classNames';
import { Link } from './Link';
import styles from './Segments.module.css';
import vhStyles from './visuallyHidden.module.css';

export interface SegmentOption<T extends string> {
  readonly value: T;
  readonly label: ReactNode;
  readonly isDisabled?: boolean;
}

export interface SegmentsProps<T extends string> {
  /** What is chosen here, for screen readers. */
  readonly label: string;
  readonly value: T;
  readonly options: readonly SegmentOption<T>[];
  readonly onChange: (value: T) => void;
  readonly isDisabled?: boolean;
  /** Id of the text that tells why it is disabled. */
  readonly describedBy?: string;
  readonly className?: string;
  /** Positions that do not fit go to a second row, instead of scrolling sideways. */
  readonly wraps?: boolean;
}

/** One switch with a few positions: a groove with the chosen one raised in it. A narrow one scrolls sideways. */
export function Segments<T extends string>({ label, value, options, onChange, isDisabled = false, describedBy, className, wraps = false }: SegmentsProps<T>) {
  const box = useRef<HTMLDivElement>(null);
  useChosenInView(box, '[data-selected]', `${value} ${options.map((option) => option.value).join()}`);
  return (
    <RadioGroup
      ref={box}
      className={joinClasses(styles.segments, className)}
      orientation="horizontal"
      data-wraps={wraps || undefined}
      value={value}
      onChange={(next) => onChange(next as T)}
      isDisabled={isDisabled}
      {...(describedBy ? { 'aria-describedby': describedBy } : {})}
    >
      <Label className={vhStyles.visuallyHidden}>{label}</Label>
      {options.map((option) => (
        <Radio key={option.value} value={option.value} isDisabled={option.isDisabled ?? false} className={styles.segment!}>
          {option.label}
        </Radio>
      ))}
    </RadioGroup>
  );
}

export interface SegmentLink {
  readonly href: string;
  readonly label: ReactNode;
  readonly isCurrent: boolean;
}

export interface SegmentLinksProps {
  /** Landmark name. */
  readonly label: string;
  readonly items: readonly SegmentLink[];
  readonly className?: string;
}

/** The same switch between pages: each position is a link. */
export function SegmentLinks({ label, items, className }: SegmentLinksProps) {
  const box = useRef<HTMLElement>(null);
  useChosenInView(box, '[aria-current]', items.map((item) => `${item.href} ${item.isCurrent} ${typeof item.label}`).join());
  return (
    <nav ref={box} className={joinClasses(styles.segments, className)} aria-label={label}>
      {items.map(({ href, label: text, isCurrent }) => (
        <Link key={href} href={href} className={styles.segment} aria-current={isCurrent ? 'page' : undefined}>
          {text}
        </Link>
      ))}
    </nav>
  );
}

/** What a lock beside one of the names adds to the row. */
const MARK_ROOM = 24;
/** A symbol before a name, with its gap. */
const SYMBOL_ROOM = 22;

/**
 * Whether a row of `SegmentLinks` with these labels has room without scrolling; null until measured. The
 * `ruler` measures it and has to be rendered in a positioned box as wide as the row may be. `symbols` counts
 * the labels with a symbol before them.
 */
export function useSegmentsFit(labels: readonly string[], symbols = 0): { readonly ruler: ReactNode; readonly fits: boolean | null } {
  const box = useRef<HTMLDivElement>(null);
  const [measured, setMeasured] = useState<{ readonly key: string; readonly fits: boolean } | null>(null);
  const key = labels.join('\n');
  useLayoutEffect(() => {
    const outer = box.current;
    const row = outer?.firstElementChild;
    if (!outer || !row) return undefined;
    const measure = () => {
      const needed = row.scrollWidth;
      const fits = needed === 0 || needed + MARK_ROOM + symbols * SYMBOL_ROOM <= outer.clientWidth;
      setMeasured((held) => (held?.key === key && held.fits === fits ? held : { key, fits }));
    };
    measure();
    if (typeof ResizeObserver !== 'function') return undefined;
    // The row too: its width changes when the font arrives.
    const observer = new ResizeObserver(measure);
    observer.observe(outer);
    observer.observe(row);
    return () => observer.disconnect();
  }, [key, symbols]);
  const ruler = (
    <div ref={box} className={styles.ruler} aria-hidden="true">
      <div className={styles.segments}>
        {labels.map((label, index) => (
          <span key={index} className={styles.segment} data-text={label} />
        ))}
      </div>
    </div>
  );
  // What was measured for other labels says nothing about these.
  return { ruler, fits: measured?.key === key ? measured.fits : null };
}
