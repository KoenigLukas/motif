import type { IntlShape } from 'react-intl';
import type { LogCounts, LogEntry, MonitoringRange } from '../../api';

/** What the page shows is in its address, so a link opens exactly that. */
export interface LogQuery {
  readonly range: MonitoringRange;
  readonly source?: LogEntry['source'];
  readonly speakerId?: string;
  readonly level: LogEntry['level'];
  readonly search?: string;
  /** Only lines before this time: the end of a chosen bar. */
  readonly until?: string;
}

export const RANGES = ['hour', 'day', 'week'] as const;
export const LEVELS = ['debug', 'info', 'warning', 'error'] as const;
export const DEFAULT_LEVEL = 'info';
export const SOURCES = ['server', 'audio', 'database', 'spotify', 'monitoring', 'speaker'] as const;

const oneOf = <T extends string>(known: readonly T[], value: string | null): T | undefined => known.find((entry) => entry === value);

export function readLogQuery(params: URLSearchParams): LogQuery {
  const source = oneOf(SOURCES, params.get('source'));
  const speakerId = params.get('speaker');
  const search = params.get('search')?.trim();
  const until = params.get('until');
  return {
    range: oneOf(RANGES, params.get('range')) ?? 'day',
    level: oneOf(LEVELS, params.get('level')) ?? DEFAULT_LEVEL,
    ...(speakerId ? { speakerId } : source ? { source } : {}),
    ...(search ? { search } : {}),
    ...(until && !Number.isNaN(Date.parse(until)) ? { until } : {}),
  };
}

/** Whether the list shows less than it does at first; the range is a choice, not a filter. */
export const isFiltered = (query: LogQuery): boolean =>
  Boolean(query.source ?? query.speakerId ?? query.search ?? query.until) || query.level !== DEFAULT_LEVEL;

export function logsHref(query: Partial<LogQuery>): string {
  const { speakerId, ...rest } = query;
  const params = new URLSearchParams({ ...rest, ...(speakerId ? { speaker: speakerId } : {}) });
  return `/admin/monitoring/logs?${params.toString()}`;
}

/** Who wrote a line: a speaker by its name, a part of motif by what it does. */
export function logSourceName(intl: IntlShape, line: Pick<LogEntry, 'source' | 'speakerId'>, names: ReadonlyMap<string, string>): string {
  const name = line.speakerId ? names.get(line.speakerId) : undefined;
  return name ?? intl.formatMessage({ id: `admin.logs.source.${line.source}` });
}

/** How many of the lines came after the newest of `before`; both are newest first. */
export function countNewer(lines: readonly LogEntry[], before: readonly LogEntry[]): number {
  const known = before[0];
  const at = known ? lines.findIndex(({ cursor, source, speakerId }) => cursor === known.cursor && source === known.source && speakerId === known.speakerId) : -1;
  return at < 0 ? lines.length : at;
}

export interface RepeatedLine {
  readonly line: LogEntry;
  readonly count: number;
}

/** The same line again and again becomes one with a count; it keeps the newest time. */
export function foldRepeats(lines: readonly LogEntry[]): readonly RepeatedLine[] {
  const same = (a: LogEntry, b: LogEntry) => a.text === b.text && a.details === b.details && a.source === b.source && a.speakerId === b.speakerId && a.level === b.level;
  const out: { line: LogEntry; count: number }[] = [];
  for (const line of lines) {
    const last = out.at(-1);
    if (last && same(last.line, line)) last.count += 1;
    else out.push({ line, count: 1 });
  }
  return out;
}

/** The level that shows what a part had: its errors, else its warnings. */
export const problemLevel = ({ errors }: Pick<LogProblems, 'errors'>) => (errors > 0 ? 'error' : 'warning');

export interface LogProblems {
  readonly source: LogEntry['source'];
  readonly speakerId?: string;
  readonly warnings: number;
  readonly errors: number;
}

const sum = (values: readonly number[]) => values.reduce((all, value) => all + value, 0);

/** Who wrote warnings and errors, the most errors first. */
export function worstSources(counts: Pick<LogCounts, 'items'>): readonly LogProblems[] {
  return counts.items
    .map(({ warnings, errors, ...who }) => ({ ...who, warnings: sum(warnings), errors: sum(errors) }))
    .sort((a, b) => b.errors - a.errors || b.warnings - a.warnings);
}

export interface TextPart {
  readonly text: string;
  readonly isMatch: boolean;
}

/** The text in parts, those that hold a searched word apart from the rest. */
export function splitAtMatches(text: string, search: string): readonly TextPart[] {
  const words = search.split(/\s+/).filter(Boolean);
  if (words.length === 0) return [{ text, isMatch: false }];
  const pattern = new RegExp(`(${words.map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})`, 'gi');
  // Splitting at a group gives the parts between the matches and the matches in turn.
  return text.split(pattern).map((part, i) => ({ text: part, isMatch: i % 2 === 1 })).filter((part) => part.text !== '');
}
