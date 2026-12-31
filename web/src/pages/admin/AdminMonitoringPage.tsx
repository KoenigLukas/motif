import { useMemo, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type ApiResult, type LogCounts, type Monitoring, type MonitoringRange, type MotifApiClient, type Speaker } from '../../api';
import { Link, Plate, SectionPane, Segments, SkeletonList, formatBytes } from '../../components';
import { joinClasses } from '../../components/classNames';
import type { NormalizedApiError } from '../../errors';
import { usePollWhileVisible } from '../../hooks/usePollWhileVisible';
import { usePageTitle } from '../../hooks/usePageTitle';
import { AlertErrorIcon, AlertSuccessIcon, AlertWarningIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { formatIsoDateTime } from '../shared/format';
import { AdminErrorAlert, AdminFrame, useAdminResource } from './adminShared';
import { LogProblemLinks } from './LogProblemLinks';
import { MonitoringChart } from './MonitoringChart';
import { MonitoringTabs } from './MonitoringTabs';
import { SpeakerReach } from './SpeakerReach';
import { logsHref, RANGES, worstSources } from './logText';
import { formatDegrees, formatMs, formatPercent, monitoringProblems } from './monitoringText';
import styles from './AdminMonitoring.module.css';

/** As often as the store reads the server. */
const POLL_MS = 15_000;
/** Offline speakers named in the tile; the speakers page has them all. */
const NAMED = 4;
/** Parts with problems named in the tile; the page with the logs has them all. */
const NAMED_SOURCES = 3;

interface MonitoringData {
  readonly state: Monitoring;
  /** Empty when they could not be read; the counts still stand. */
  readonly speakers: readonly Speaker[];
  readonly counts: LogCounts | null;
}

async function readMonitoring(api: MotifApiClient, range: MonitoringRange, signal: AbortSignal): Promise<ApiResult<MonitoringData>> {
  const [state, speakers, counts] = await Promise.all([
    callApi(() => api.client.GET('/admin/monitoring', { params: { query: { range } }, signal })),
    callApi(() => api.client.GET('/speakers', { signal })),
    callApi(() => api.client.GET('/admin/logs/counts', { params: { query: { range } }, signal })),
  ]);
  if (!state.ok) return state;
  return {
    ...state,
    data: { state: state.data, speakers: speakers.ok ? speakers.data.items : [], counts: counts.ok && counts.data.available ? counts.data : null },
  };
}

/** /admin/monitoring: one sentence, the values now, and their course (ADR 0183). */
export function AdminMonitoringPage() {
  const { api } = useSession();
  const intl = useIntl();
  const [range, setRange] = useState<MonitoringRange>('hour');
  const wanted = useRef<MonitoringRange>('hour');
  const [failure, setFailure] = useState<NormalizedApiError | null>(null);
  const page = useAdminResource<MonitoringData>(async (signal) => {
    const result = api ? await readMonitoring(api, wanted.current, signal) : await noClient();
    if (!signal.aborted) setFailure(result.ok ? null : result.error);
    return result;
  });
  const { refresh, data } = page;
  usePollWhileVisible(refresh, POLL_MS);
  const names = useMemo(() => new Map(data?.speakers.map((speaker) => [speaker.id, speaker.name])), [data]);
  usePageTitle(intl.formatMessage({ id: 'shell.title.format' }, { screen: intl.formatMessage({ id: 'admin.monitoring.title' }) }));
  const chooseRange = (next: MonitoringRange) => {
    wanted.current = next;
    setRange(next);
    void refresh();
  };
  return (
    <AdminFrame current="monitoring">
      <MonitoringTabs current="overview" />
      {data ? (
        <>
          <Verdict state={data.state} failure={failure} />
          <Tiles data={data} names={names} isOld={failure !== null} />
          <History state={data.state} names={names} range={range} onRange={chooseRange} />
        </>
      ) : page.error ? (
        <AdminErrorAlert error={page.error} onRetry={() => void page.reload()} fills />
      ) : (
        <SkeletonList statusText={intl.formatMessage({ id: 'admin.monitoring.loading' })} onRetry={() => void page.reload()} />
      )}
    </AdminFrame>
  );
}

function Verdict({ state, failure }: { readonly state: Monitoring; readonly failure: NormalizedApiError | null }) {
  const intl = useIntl();
  const [worst, ...others] = monitoringProblems(intl, state, failure);
  const Glyph = worst === undefined ? AlertSuccessIcon : worst.level === 'bad' ? AlertErrorIcon : AlertWarningIcon;
  return (
    <Plate as="section" className={styles.verdict} aria-label={intl.formatMessage({ id: 'admin.monitoring.title' })}>
      <span className={styles.glyph} data-level={worst?.level ?? 'ok'} aria-hidden="true"><Glyph /></span>
      <div className={styles.verdictWords}>
        <p className={styles.sentence} role="status">{worst?.text ?? intl.formatMessage({ id: 'admin.monitoring.fine' })}</p>
        {others.map((problem) => <p key={problem.text} className={styles.also}>{problem.text}</p>)}
        {failure ? (
          <p className={styles.also}>{intl.formatMessage({ id: 'admin.monitoring.oldValues' }, { time: intl.formatTime(state.at) })}</p>
        ) : null}
      </div>
    </Plate>
  );
}

function Tile({ title, value, children }: { readonly title: string; readonly value: ReactNode; readonly children: ReactNode }) {
  return (
    <Plate as="section" className={styles.tile} aria-label={title}>
      <h2 className={styles.tileTitle}>{title}</h2>
      <p className={styles.value}>{value}</p>
      <div className={styles.details}>{children}</div>
    </Plate>
  );
}

interface TilesProps {
  readonly data: MonitoringData;
  readonly names: ReadonlyMap<string, string>;
  readonly isOld: boolean;
}

function Tiles({ data, names, isOld }: TilesProps) {
  const intl = useIntl();
  const { server, database, playback, speakers, requests, libraries } = data.state;
  const offline = data.speakers.filter((speaker) => !speaker.online);
  const unnamed = speakers.total - speakers.online - Math.min(NAMED, offline.length);
  return (
    <div className={joinClasses(styles.tiles, isOld && styles.old)}>
      <Tile title={intl.formatMessage({ id: 'admin.monitoring.server' })} value={formatBytes(intl, server.memoryBytes)}>
        <p>{intl.formatMessage({ id: 'admin.monitoring.server.memory' })}</p>
        <p>
          {requests.medianMs === undefined
            ? intl.formatMessage({ id: 'admin.monitoring.server.quiet' })
            : intl.formatMessage({ id: 'admin.monitoring.server.answers' }, { time: formatMs(intl, requests.medianMs) })}
        </p>
        <p>{intl.formatMessage({ id: 'admin.monitoring.server.since' }, { date: formatIsoDateTime(intl, server.startedAt) })}</p>
      </Tile>
      <Tile
        title={intl.formatMessage({ id: 'admin.monitoring.database' })}
        value={database.reachable ? formatBytes(intl, database.sizeBytes ?? 0) : intl.formatMessage({ id: 'admin.monitoring.database.gone' })}
      >
        {database.reachable ? (
          <>
            <p>{intl.formatMessage({ id: 'admin.monitoring.database.stored' })}</p>
            <p>{intl.formatMessage({ id: 'admin.monitoring.server.answers' }, { time: formatMs(intl, database.answerMs ?? 0) })}</p>
            <p>{intl.formatMessage({ id: 'admin.monitoring.database.libraries' }, { total: libraries.total, open: libraries.total - libraries.unavailable })}</p>
          </>
        ) : null}
      </Tile>
      <Tile
        title={intl.formatMessage({ id: 'admin.monitoring.playback' })}
        value={intl.formatMessage({ id: 'admin.monitoring.playback.playing' }, { count: playback.playing })}
      >
        {playback.sessions > playback.playing ? (
          <p>{intl.formatMessage({ id: 'admin.monitoring.playback.waiting' }, { count: playback.sessions - playback.playing })}</p>
        ) : null}
        <p>{intl.formatMessage({ id: 'admin.monitoring.playback.songs' }, { count: playback.songsStarted })}</p>
        {playback.songsFailed > 0 ? <p>{intl.formatMessage({ id: 'admin.monitoring.playback.failed' }, { count: playback.songsFailed })}</p> : null}
      </Tile>
      <Tile
        title={intl.formatMessage({ id: 'admin.monitoring.speakers' })}
        value={intl.formatMessage({ id: 'admin.monitoring.speakers.online' }, { online: speakers.online, total: speakers.total })}
      >
        {offline.length > 0 ? (
          <>
            <p>{intl.formatMessage({ id: 'admin.monitoring.speakers.offline' })}</p>
            <ul className={styles.names}>
              {offline.slice(0, NAMED).map((speaker) => (
                <li key={speaker.id}><Link href={`/speakers/${speaker.id}`}>{speaker.name}</Link></li>
              ))}
              {unnamed > 0 ? <li><Link href="/speakers">{intl.formatMessage({ id: 'admin.monitoring.speakers.more' }, { count: unnamed })}</Link></li> : null}
            </ul>
          </>
        ) : speakers.total > 0 && speakers.online === speakers.total ? (
          <p>{intl.formatMessage({ id: 'admin.monitoring.speakers.all' })}</p>
        ) : null}
      </Tile>
      <MachineTile host={data.state.host} />
      {data.counts ? <LogsTile counts={data.counts} range={data.state.range} names={names} /> : null}
    </div>
  );
}

function MachineTile({ host }: { readonly host: Monitoring['host'] }) {
  const intl = useIntl();
  const usedOf = (id: 'admin.monitoring.machine.memory' | 'admin.monitoring.machine.disk', used: number | undefined, total: number | undefined) =>
    used === undefined || total === undefined ? null : <p>{intl.formatMessage({ id }, { used: formatBytes(intl, used), total: formatBytes(intl, total) })}</p>;
  return (
    <Tile
      title={intl.formatMessage({ id: 'admin.monitoring.machine' })}
      value={host.cpuPercent === undefined ? intl.formatMessage({ id: 'admin.monitoring.machine.cores' }, { count: host.cores ?? 1 }) : formatPercent(intl, host.cpuPercent)}
    >
      {host.cpuPercent === undefined ? null : <p>{intl.formatMessage({ id: 'admin.monitoring.machine.busy' }, { count: host.cores ?? 1 })}</p>}
      {usedOf('admin.monitoring.machine.memory', host.memoryUsedBytes, host.memoryTotalBytes)}
      {usedOf('admin.monitoring.machine.disk', host.diskUsedBytes, host.diskTotalBytes)}
      {host.temperatureCelsius === undefined ? null : <p>{formatDegrees(intl, host.temperatureCelsius)}</p>}
      {host.startedAt ? <p>{intl.formatMessage({ id: 'admin.monitoring.server.since' }, { date: formatIsoDateTime(intl, host.startedAt) })}</p> : null}
    </Tile>
  );
}

function LogsTile({ counts, range, names }: { readonly counts: LogCounts; readonly range: MonitoringRange; readonly names: ReadonlyMap<string, string> }) {
  const intl = useIntl();
  const problems = worstSources(counts);
  const errors = problems.reduce((all, entry) => all + entry.errors, 0);
  return (
    <Tile title={intl.formatMessage({ id: 'admin.logs.title' })} value={intl.formatMessage({ id: 'admin.logs.tile.errors' }, { count: errors })}>
      <p>{intl.formatMessage({ id: `admin.logs.tile.${range}` })}</p>
      {problems.length > 0 ? <LogProblemLinks problems={problems.slice(0, NAMED_SOURCES)} names={names} range={range} /> : null}
      <Link href={logsHref({ range })} className={styles.allLogs}>{intl.formatMessage({ id: 'admin.logs.tile.open' })}</Link>
    </Tile>
  );
}

interface HistoryProps {
  readonly state: Monitoring;
  readonly names: ReadonlyMap<string, string>;
  readonly range: MonitoringRange;
  readonly onRange: (range: MonitoringRange) => void;
}

function History({ state, names, range, onRange }: HistoryProps) {
  const intl = useIntl();
  const heading = intl.formatMessage({ id: 'admin.monitoring.history' });
  if (!state.history) {
    return (
      <SectionPane title={heading}>
        <p className={styles.none}>{intl.formatMessage({ id: 'admin.monitoring.history.none' })}</p>
      </SectionPane>
    );
  }
  const series = (name: Monitoring['series'][number]['name']) => state.series.find((entry) => entry.name === name);
  const first = state.series[0];
  if (!first) return null;
  const values = (name: Parameters<typeof series>[0]) => series(name)?.values ?? [];
  const time = { from: first.from, stepSeconds: first.stepSeconds };
  const percent = (value: number) => formatPercent(intl, value);
  const hasMeasured = (name: Parameters<typeof series>[0]) => values(name).some((value) => value !== null);
  const whole = (value: number) => intl.formatNumber(value, { maximumFractionDigits: 0 });
  return (
    <SectionPane
      title={heading}
      tool={
        <Segments
          label={intl.formatMessage({ id: 'admin.monitoring.range' })}
          value={range}
          options={RANGES.map((value) => ({ value, label: intl.formatMessage({ id: `admin.monitoring.range.${value}` }) }))}
          onChange={onRange}
        />
      }
    >
      <div className={styles.charts} aria-busy={state.range !== range}>
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.playing' })} lines={[{ values: values('playing') }]} format={whole} isCount least={2} />
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.speakers' })} lines={[{ values: values('speakersOnline') }]} format={whole} isCount least={state.speakers.total} />
        <MonitoringChart
          {...time}
          title={intl.formatMessage({ id: 'admin.monitoring.chart.answers' })}
          lines={[
            { name: intl.formatMessage({ id: 'admin.monitoring.chart.median' }), values: values('answerMedianMs') },
            { name: intl.formatMessage({ id: 'admin.monitoring.chart.p95' }), values: values('answerP95Ms') },
          ]}
          format={(value) => formatMs(intl, value)}
          className={styles.wide}
        />
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.memory' })} lines={[{ values: values('memoryBytes') }]} format={(value) => formatBytes(intl, value)} />
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.cpu' })} note={intl.formatMessage({ id: 'admin.monitoring.chart.cpuNote' })} lines={[{ values: values('cpuPercent') }]} format={percent} least={5} />
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.hostCpu' })} lines={[{ values: values('hostCpuPercent') }]} format={percent} least={10} />
        <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.hostMemory' })} lines={[{ values: values('hostMemoryPercent') }]} format={percent} least={100} />
        {hasMeasured('hostTemperature') ? (
          <MonitoringChart {...time} title={intl.formatMessage({ id: 'admin.monitoring.chart.temperature' })} lines={[{ values: values('hostTemperature') }]} format={(value) => formatDegrees(intl, value)} least={80} />
        ) : null}
        {state.speakers.course && state.speakers.course.length > 0 ? <SpeakerReach courses={state.speakers.course} names={names} range={state.range} hasLogs={state.logs === true} /> : null}
      </div>
    </SectionPane>
  );
}
