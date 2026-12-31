import { useId, useState, type KeyboardEvent, type MouseEvent, type PointerEvent } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from '../../components/classNames';
import { axisEnd } from './monitoringText';
import styles from './AdminMonitoring.module.css';

export interface ChartLine {
  /** What the line is, when the chart has two. */
  readonly name?: string;
  readonly values: readonly (number | null)[];
}

export interface MonitoringChartProps {
  readonly title: string;
  /** What a number means, when its unit does not say so. */
  readonly note?: string;
  /** The main line in ink, a second one quiet. */
  readonly lines: readonly [ChartLine, ChartLine?];
  readonly from: string;
  readonly stepSeconds: number;
  readonly format: (value: number) => string;
  /** Whole things: the line goes in steps. */
  readonly isCount?: boolean;
  /** Two counts for each step, one on top of the other, as bars. */
  readonly isBars?: boolean;
  /** A click, a tap or Enter opens what belongs to a step; `hint` says so. */
  readonly onOpen?: (step: number) => void;
  readonly hint?: string;
  /** The step that is open now; it stays marked. */
  readonly opened?: number;
  /** The axis reaches at least this far. */
  readonly least?: number;
  readonly className?: string;
}

const WIDTH = 100;
const HEIGHT = 40;

/** The path of a line, with a gap where nothing was measured. A lone point becomes a dot (round line ends). */
export function linePath(values: readonly (number | null)[], end: number, isCount: boolean): string {
  const dx = WIDTH / Math.max(1, values.length - 1);
  const parts: string[] = [];
  values.forEach((value, i) => {
    if (value === null) return;
    const x = (i * dx).toFixed(2);
    const y = (HEIGHT - (Math.min(value, end) / end) * HEIGHT).toFixed(2);
    if (i === 0 || values[i - 1] == null) parts.push(`M${x} ${y}h0`);
    else parts.push(isCount ? `H${x}V${y}` : `L${x} ${y}`);
  });
  return parts.join('');
}

/** One bar for each step that has something, on top of the values of `below`. */
export function barPath(values: readonly (number | null)[], below: readonly (number | null)[], end: number): string {
  const width = WIDTH / values.length;
  return values
    .map((value, i) => {
      if (!value) return '';
      const bottom = HEIGHT - ((below[i] ?? 0) / end) * HEIGHT;
      return `M${((i + 0.15) * width).toFixed(2)} ${bottom.toFixed(2)}v${(-(value / end) * HEIGHT).toFixed(2)}h${(0.7 * width).toFixed(2)}V${bottom.toFixed(2)}z`;
    })
    .join('');
}

const lastKnown = (values: readonly (number | null)[]): number => values.findLastIndex((value) => value !== null);

/**
 * One value over time. The head says the last value, or the one under the pointer, a finger or the arrow keys;
 * so nothing lies over the line. Colour means music in motif, so the lines are ink.
 */
export function MonitoringChart({ title, note, lines, from, stepSeconds, format, isCount = false, isBars = false, onOpen, hint, opened = -1, least = 0, className }: MonitoringChartProps) {
  const intl = useIntl();
  const id = useId();
  const [picked, setPicked] = useState<number | null>(null);
  const shown = lines.filter((line) => line !== undefined);
  const count = lines[0].values.length;
  const last = Math.max(...shown.map((line) => lastKnown(line.values)));
  const at = Math.min(picked ?? last, count - 1);
  const largest = isBars
    ? Math.max(0, ...lines[0].values.map((value, i) => (value ?? 0) + (lines[1]?.values[i] ?? 0)))
    : Math.max(0, ...shown.flatMap((line) => line.values.map((value) => value ?? 0)));
  const end = isCount ? Math.max(1, largest, least) : Math.max(axisEnd(largest), least);
  const start = new Date(from).getTime();
  const isLong = stepSeconds * count > 25 * 3600;
  const time = (index: number) =>
    intl.formatDate(start + index * stepSeconds * 1000, {
      ...(isLong ? { weekday: 'short' } : {}),
      hour: 'numeric',
      minute: '2-digit',
    });
  const words = (line: ChartLine) => {
    // Bars are counts: nobody looks for those of the last step, but for how many there were.
    if (isBars && picked === null) return format(line.values.reduce<number>((all, value) => all + (value ?? 0), 0));
    const value = line.values[at] ?? null;
    return value === null ? intl.formatMessage({ id: 'admin.monitoring.chart.none' }) : format(value);
  };
  const stepAt = (event: PointerEvent<HTMLElement> | MouseEvent<HTMLElement>) => {
    const box = event.currentTarget.getBoundingClientRect();
    const share = (event.clientX - box.left) / Math.max(1, box.width);
    const inside = Math.min(1, Math.max(0, share));
    return isBars ? Math.min(count - 1, Math.floor(inside * count)) : Math.round(inside * (count - 1));
  };
  const pick = (event: PointerEvent<HTMLElement>) => setPicked(stepAt(event));
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Enter') onOpen?.(at);
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: count - 1 }[event.key];
    if (to === undefined) return;
    event.preventDefault();
    setPicked(Math.min(count - 1, Math.max(0, to)));
  };
  const leftOf = (step: number) => `${(isBars ? (step + 0.5) / count : step / Math.max(1, count - 1)) * 100}%`;
  const left = leftOf(at);
  return (
    <figure className={joinClasses(styles.chart, className)} aria-labelledby={id}>
      <figcaption className={styles.chartHead}>
        <span id={id} className={styles.chartTitle}>{title}</span>
        {note ? <span className={styles.chartNote}>{note}</span> : null}
        <span className={styles.readout}>
          {last < 0
            ? null
            : shown.map((line, i) => (
                <span key={i} className={styles.reading}>
                  {line.name ? <i className={joinClasses(styles.key, i > 0 && styles.quiet)} aria-hidden="true" /> : null}
                  {line.name ? <span className={styles.readingName}>{line.name}</span> : null}
                  <b className={styles.readingValue}>{words(line)}</b>
                </span>
              ))}
          {picked !== null && last >= 0 ? <span className={styles.readingTime}>{time(at)}</span> : null}
        </span>
      </figcaption>
      {last < 0 ? (
        <p className={styles.chartEmpty}>{intl.formatMessage({ id: 'admin.monitoring.chart.empty' })}</p>
      ) : (
        <>
          <div
            className={styles.plot}
            role="slider"
            tabIndex={0}
            aria-labelledby={id}
            aria-valuemin={0}
            aria-valuemax={count - 1}
            aria-valuenow={at}
            aria-valuetext={`${time(at)}: ${shown.map((line) => [line.name, words(line)].filter(Boolean).join(' ')).join(', ')}`}
            onPointerDown={pick}
            onPointerMove={pick}
            onPointerLeave={() => setPicked(null)}
            onBlur={() => setPicked(null)}
            onKeyDown={onKeyDown}
            {...(onOpen ? { onClick: (event: MouseEvent<HTMLElement>) => onOpen(stepAt(event)) } : {})}
          >
            <span className={styles.axisEnd} aria-hidden="true">{format(end)}</span>
            <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} preserveAspectRatio="none" className={styles.lines} aria-hidden="true">
              {isBars
                ? shown.map((line, i) => (
                    <path key={i} d={barPath(line.values, i > 0 ? lines[0].values : [], end)} className={joinClasses(styles.bar, i > 0 && styles.quiet)} />
                  ))
                : shown.map((line, i) => (
                    <path key={i} d={linePath(line.values, end, isCount)} className={joinClasses(styles.line, i > 0 && styles.quiet)} />
                  )).reverse()}
            </svg>
            {opened >= 0 && opened < count ? <span className={styles.opened} style={{ left: leftOf(opened), width: `${100 / count}%` }} aria-hidden="true" /> : null}
            {picked !== null ? <span className={styles.cursor} style={{ left }} aria-hidden="true" /> : null}
            {isBars ? null : shown.map((line, i) => {
              const value = line.values[at] ?? null;
              return value === null ? null : (
                <span
                  key={i}
                  className={joinClasses(styles.point, i > 0 && styles.quiet)}
                  style={{ left, top: `${(1 - Math.min(value, end) / end) * 100}%` }}
                  aria-hidden="true"
                />
              );
            })}
          </div>
          <div className={styles.times} aria-hidden="true">
            <span>{time(0)}</span>
            <span>{intl.formatMessage({ id: 'admin.monitoring.chart.now' })}</span>
          </div>
          {hint ? <p className={styles.chartNote}>{hint}</p> : null}
        </>
      )}
    </figure>
  );
}
