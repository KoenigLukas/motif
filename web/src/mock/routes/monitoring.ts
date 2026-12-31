import { http, HttpResponse, type HttpHandler } from 'msw';
import type { LogEntry, Schemas } from '../../api';
import { createErrorResponse, guard, type RouteContext } from './common';

type Range = Schemas['MonitoringRange'];

const STEPS: Readonly<Record<Range, readonly [seconds: number, count: number]>> = {
  hour: [60, 61],
  day: [900, 97],
  week: [7200, 85],
};


const LEVELS: readonly LogEntry['level'][] = ['debug', 'info', 'warning', 'error'];
const LINE_EVERY_MS = 40_000;
/** What the parts write, over and over. */
const WRITTEN: readonly Omit<LogEntry, 'cursor' | 'at'>[] = [
  { source: 'server', level: 'info', component: 'playback', text: 'session started', details: 'room=Kitchen' },
  { source: 'server', level: 'debug', component: 'http', text: 'request', details: 'route=/api/v1/me status=200' },
  { source: 'audio', level: 'warning', text: 'No data for the stream' },
  { source: 'database', level: 'info', text: 'checkpoint complete' },
  { source: 'speaker', level: 'info', text: 'sound card opened' },
  { source: 'speaker', level: 'error', text: 'sound card lost' },
];

/** getMonitoring, getLogs, getLogCounts (FR-OPS-008): a system in order, with a made-up course that repeats. */
export function createMonitoringRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;
  return [
    http.get(endpoint('/admin/monitoring'), ({ request }): HttpResponse<Schemas['Monitoring'] | Schemas['ErrorResponse']> => {
      const result = guard(ctx, request, { admin: true });
      if ('response' in result) {
        return result.response;
      }
      const range = (new URL(request.url).searchParams.get('range') ?? 'hour') as Range;
      if (!(range in STEPS)) {
        return createErrorResponse('invalid_request');
      }
      const now = store.getWorld().now();
      const [stepSeconds, count] = STEPS[range];
      const end = Math.floor(now / (stepSeconds * 1000)) * stepSeconds * 1000;
      const from = new Date(end - (count - 1) * stepSeconds * 1000).toISOString();
      const course = (name: Schemas['MonitoringSeries']['name'], base: number, swing: number): Schemas['MonitoringSeries'] => ({
        name,
        from,
        stepSeconds,
        values: Array.from({ length: count }, (_, i) => Math.round((base + swing * Math.sin(i / 5)) * 100) / 100),
      });
      const online = 3;
      return HttpResponse.json<Schemas['Monitoring']>({
        at: new Date(now).toISOString(),
        range,
        server: { version: 'mock', startedAt: new Date(now - 86_400_000).toISOString(), memoryBytes: 48_000_000, cpuPercent: 1.2, openPages: 1 },
        requests: { count: 42, failed: 0, medianMs: 2.4, p95Ms: 18 },
        database: { reachable: true, answerMs: 0.4, sizeBytes: 12_000_000, connectionsInUse: 1, connectionsMax: 10 },
        playback: { engineReady: true, sessions: 1, playing: 1, bySource: [{ source: 'file', sessions: 1 }], songsStarted: 7, songsFailed: 0 },
        speakers: {
          total: online,
          online,
          course: store.getSpeakers().map(({ id }, n) => ({ speakerId: id, values: Array.from({ length: count }, (_, i) => (n === 1 && i > 20 && i < 24 ? 0 : 1)) })),
        },
        libraries: { total: 2, unavailable: 0 },
        host: { cores: 4, cpuPercent: 8.5, memoryUsedBytes: 1.6e9, memoryTotalBytes: 4e9, diskUsedBytes: 21e9, diskTotalBytes: 64e9, temperatureCelsius: 51, startedAt: new Date(now - 9 * 86_400_000).toISOString() },
        logs: true,
        history: true,
        series: [
          course('memoryBytes', 48e6, 4e6),
          course('cpuPercent', 1.4, 0.8),
          course('answerMedianMs', 2.4, 0.6),
          course('answerP95Ms', 18, 7),
          course('playing', 1, 0),
          course('speakersOnline', online, 0),
          course('hostCpuPercent', 9, 5),
          course('hostMemoryPercent', 40, 3),
          course('hostTemperature', 51, 4),
        ],
      });
    }),

    http.get(endpoint('/admin/logs'), ({ request }): HttpResponse<Schemas['LogPage'] | Schemas['ErrorResponse']> => {
      const result = guard(ctx, request, { admin: true });
      if ('response' in result) return result.response;
      const params = new URL(request.url).searchParams;
      const level = LEVELS.indexOf((params.get('level') ?? 'info') as LogEntry['level']);
      const range = (params.get('range') ?? 'hour') as Range;
      const limit = Number(params.get('limit') ?? 100);
      if (level < 0 || !(range in STEPS) || !(limit >= 1 && limit <= 1000)) return createErrorResponse('invalid_request');
      const now = store.getWorld().now();
      const [stepSeconds, count] = STEPS[range];
      const words = (params.get('search') ?? '').toLowerCase().split(/\s+/);
      const speakerId = store.getSpeakers()[0]?.id;
      const newest = Math.floor(now / LINE_EVERY_MS);
      const before = params.get('before');
      const items: LogEntry[] = [];
      for (let i = newest; items.length <= limit && now - i * LINE_EVERY_MS < stepSeconds * (count - 1) * 1000; i -= 1) {
        const at = new Date(i * LINE_EVERY_MS).toISOString();
        const written = WRITTEN[i % WRITTEN.length]!;
        const line: LogEntry = { ...written, at, cursor: at, ...(written.source === 'speaker' && speakerId ? { speakerId } : {}) };
        const hasWords = words.every((word) => [line.text, line.component, line.details].join(' ').toLowerCase().includes(word));
        if (
          LEVELS.indexOf(line.level) >= level && hasWords && (before === null || at < before) &&
          line.source === (params.get('source') ?? line.source) && line.speakerId === (params.get('speakerId') ?? line.speakerId)
        ) items.push(line);
      }
      return HttpResponse.json<Schemas['LogPage']>({ available: true, items: items.slice(0, limit), more: items.length > limit });
    }),

    http.get(endpoint('/admin/logs/counts'), ({ request }): HttpResponse<Schemas['LogCounts'] | Schemas['ErrorResponse']> => {
      const result = guard(ctx, request, { admin: true });
      if ('response' in result) return result.response;
      const range = (new URL(request.url).searchParams.get('range') ?? 'hour') as Range;
      if (!(range in STEPS)) return createErrorResponse('invalid_request');
      const [stepSeconds, count] = STEPS[range];
      const steps = count - 1;
      const from = Math.floor(store.getWorld().now() / (stepSeconds * 1000)) * stepSeconds * 1000 - (steps - 1) * stepSeconds * 1000;
      const every = (n: number, value: number) => Array.from({ length: steps }, (_, i) => (i % n === 0 ? value : 0));
      const speakerId = store.getSpeakers()[0]?.id;
      return HttpResponse.json<Schemas['LogCounts']>({
        available: true,
        from: new Date(from).toISOString(),
        stepSeconds,
        items: [
          { source: 'audio', warnings: every(4, 1), errors: every(steps, 0) },
          ...(speakerId ? [{ source: 'speaker' as const, speakerId, warnings: every(steps, 0), errors: every(9, 1) }] : []),
        ],
      });
    }),
  ];
}
