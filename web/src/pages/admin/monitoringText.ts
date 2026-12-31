import type { IntlShape } from 'react-intl';
import type { Monitoring } from '../../api';
import type { NormalizedApiError } from '../../errors';
import type { MessageId } from '../../i18n';

/** Slower than this is felt after a click. */
const SLOW_MS = 2000;
/** Of 100: above this the disk is nearly full. */
const FULL_DISK = 90;
/** Of 100: above this other programs get slow. */
const FULL_MEMORY = 95;
/** Degrees Celsius: a Raspberry Pi slows itself down from here on. */
const HOT = 80;
/** With fewer requests one slow answer would decide. */
const SLOW_MIN_REQUESTS = 20;

/** One failed request in this many is more than an accident. */
const FAILED_SHARE = 20;

export interface MonitoringProblem {
  readonly text: string;
  /** Broken, or only worth a look. */
  readonly level: 'bad' | 'warn';
}

/**
 * What is wrong, the worst first; empty while everything runs. `failure` is that of the last read: then the
 * numbers on the page are old, so it is all there is to say.
 */
export function monitoringProblems(intl: IntlShape, state: Monitoring, failure: NormalizedApiError | null): readonly MonitoringProblem[] {
  const problem = (level: MonitoringProblem['level'], id: MessageId, values: Record<string, number> = {}): MonitoringProblem => ({
    level,
    text: intl.formatMessage({ id }, values),
  });
  if (failure) {
    if (failure.code === 'database_unavailable') return [problem('bad', 'admin.monitoring.problem.database')];
    return [problem('bad', failure.kind === 'network' ? 'admin.monitoring.problem.server' : 'admin.monitoring.problem.read')];
  }
  if (!state.database.reachable) return [problem('bad', 'admin.monitoring.problem.database')]; // the other counts come from it
  const found: MonitoringProblem[] = [];
  const { playback, libraries, speakers, requests } = state;
  if (!playback.engineReady) found.push(problem('bad', 'admin.monitoring.problem.engine'));
  if (libraries.unavailable > 0) found.push(problem('bad', 'admin.monitoring.problem.libraries', { count: libraries.unavailable }));
  const { host } = state;
  const isAbove = (used: number | undefined, total: number | undefined, limit: number) => used !== undefined && total !== undefined && used * 100 >= total * limit;
  if (isAbove(host.diskUsedBytes, host.diskTotalBytes, FULL_DISK)) found.push(problem('bad', 'admin.monitoring.problem.disk'));
  if (requests.failed > 0) found.push(problem(requests.failed * FAILED_SHARE >= requests.count ? 'bad' : 'warn', 'admin.monitoring.problem.failed', { count: requests.failed }));
  if (isAbove(host.memoryUsedBytes, host.memoryTotalBytes, FULL_MEMORY)) found.push(problem('warn', 'admin.monitoring.problem.memory'));
  if ((host.temperatureCelsius ?? 0) >= HOT) found.push(problem('warn', 'admin.monitoring.problem.hot'));
  const offline = speakers.total - speakers.online;
  if (offline > 0) {
    found.push(problem('warn', speakers.online === 0 && offline > 1 ? 'admin.monitoring.problem.allSpeakers' : 'admin.monitoring.problem.speakers', { count: offline }));
  }
  if (requests.count >= SLOW_MIN_REQUESTS && (requests.p95Ms ?? 0) > SLOW_MS) found.push(problem('warn', 'admin.monitoring.problem.slow'));
  if (state.logs === false) found.push(problem('warn', 'admin.monitoring.problem.logs'));
  return found;
}

/** "3 ms", "0.4 ms", "1.2 s". */
export function formatMs(intl: IntlShape, ms: number): string {
  const [unit, value] = ms >= 1000 ? (['second', ms / 1000] as const) : (['millisecond', ms] as const);
  return intl.formatNumber(value, { style: 'unit', unit, maximumFractionDigits: value < 10 ? 1 : 0 });
}

/** A number of 100 as a percentage, with a decimal while it is small. */
export function formatPercent(intl: IntlShape, value: number): string {
  return intl.formatNumber(value / 100, { style: 'percent', maximumFractionDigits: value < 10 ? 1 : 0 });
}

export function formatDegrees(intl: IntlShape, celsius: number): string {
  return intl.formatNumber(celsius, { style: 'unit', unit: 'celsius', maximumFractionDigits: 0 });
}

/** The end of a value axis: 1, 2, 2.5 or 5 times a power of ten, at or above every value. */
export function axisEnd(largest: number): number {
  if (!(largest > 0)) return 1;
  const power = 10 ** Math.floor(Math.log10(largest));
  return power * ([1, 2, 2.5, 5, 10].find((step) => step * power >= largest * (1 - 1e-9)) ?? 10);
}

export interface ReachRun {
  readonly reach: 'on' | 'partly' | 'off' | 'unknown';
  readonly steps: number;
}

/** A course from 0 (away) to 1 (reachable) as runs of the same state. */
export function reachRuns(values: readonly (number | null)[]): readonly ReachRun[] {
  const runs: { reach: ReachRun['reach']; steps: number }[] = [];
  for (const value of values) {
    const reach = value === null ? 'unknown' : value >= 1 ? 'on' : value > 0 ? 'partly' : 'off';
    const last = runs.at(-1);
    if (last?.reach === reach) last.steps += 1;
    else runs.push({ reach, steps: 1 });
  }
  return runs;
}

/** The share of the measured time in which the speaker could be reached; null when nothing was measured. */
export function reachShare(values: readonly (number | null)[]): number | null {
  const measured = values.filter((value) => value !== null);
  return measured.length === 0 ? null : measured.reduce((all, value) => all + value, 0) / measured.length;
}
