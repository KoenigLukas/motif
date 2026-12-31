import { useEffect, useMemo, useState } from 'react';
import { ToggleButton, ToggleButtonGroup } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { useSearchParams } from 'react-router';
import { callApi, noClient, type LogCounts, type LogEntry, type MonitoringRange, type Speaker } from '../../api';
import { Button, SearchField, SectionPane, Segments, Select, SkeletonList, Switch } from '../../components';
import { usePageTitle } from '../../hooks/usePageTitle';
import { usePollWhileVisible } from '../../hooks/usePollWhileVisible';
import { useRereadOnChange } from '../../hooks/useRereadOnChange';
import { useSession } from '../../session/SessionContext';
import { formatIsoDateTime } from '../shared/format';
import { AdminErrorAlert, AdminFrame, useAdminResource } from './adminShared';
import { LogLines } from './LogLines';
import { MonitoringChart } from './MonitoringChart';
import { MonitoringTabs } from './MonitoringTabs';
import { countNewer, isFiltered, LEVELS, logSourceName, problemLevel, RANGES, SOURCES, readLogQuery, worstSources, type LogProblems, type LogQuery } from './logText';
import { useLogs } from './useLogs';
import styles from './AdminLogs.module.css';

const COUNTS_POLL_MS = 15_000;
/** The words are looked for when the typing pauses. */
const TYPING_MS = 300;
const EVERYTHING = 'everything';

/** /admin/monitoring/logs: what the server, its helpers and every speaker wrote, in one list (ADR 0187). */
export function AdminLogsPage() {
  const intl = useIntl();
  const { api } = useSession();
  const [params, setParams] = useSearchParams();
  const query = readLogQuery(params);
  const asked = JSON.stringify(query);
  // Where each older page begins, for the filters they were turned with; other filters begin at the first page.
  const [turned, setTurned] = useState<{ readonly asked: string; readonly starts: readonly string[] }>({ asked, starts: [] });
  const starts = turned.asked === asked ? turned.starts : [];
  const [isLive, setIsLive] = useState(true);
  const isNewest = starts.length === 0 && !query.until;
  const logs = useLogs(query, starts.at(-1) ?? query.until, isNewest && isLive);
  // The lines somebody reads further down: they stay, so nothing moves under their eyes, and the new ones are counted.
  const [held, setHeld] = useState<typeof logs.lines>(null);
  const kept = isNewest && held?.key === logs.lines?.key ? held : null;
  const lines = kept ?? logs.lines;
  const speakers = useAdminResource<readonly Speaker[]>(async (signal) => {
    const result = api ? await callApi(() => api.client.GET('/speakers', { signal })) : await noClient();
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const names = useMemo(() => new Map(speakers.data?.map((speaker) => [speaker.id, speaker.name])), [speakers.data]);
  const title = intl.formatMessage({ id: 'admin.logs.title' });
  usePageTitle(intl.formatMessage({ id: 'shell.title.format' }, { screen: title }));

  const change = (entries: Readonly<Record<string, string | null>>) => {
    setHeld(null);
    setParams(
      (before) => {
        const next = new URLSearchParams(before);
        for (const [name, value] of Object.entries(entries)) {
          if (value) next.set(name, value);
          else next.delete(name);
        }
        return next;
      },
      { replace: true },
    );
  };
  const reset = () => change({ source: null, speaker: null, level: null, search: null, until: null });
  const turn = (to: readonly string[]) => {
    setHeld(null);
    setTurned({ asked, starts: to });
  };
  const isOff = lines !== null && !lines.available;

  return (
    <AdminFrame current="monitoring">
      <MonitoringTabs current="logs" />
      {isOff ? null : (
        <Problems query={query} names={names} onChange={change} />
      )}
      <SectionPane
        title={title}
        tool={isFiltered(query) ? <Button variant="onPane" onPress={reset}>{intl.formatMessage({ id: 'admin.logs.reset' })}</Button> : null}
      >
        <Filters query={query} speakers={speakers.data ?? []} onChange={change} />
        <div className={styles.state}>
          {isNewest ? (
            <>
              <Switch label={intl.formatMessage({ id: 'admin.logs.live' })} isSelected={isLive} onChange={setIsLive} className={styles.live} />
              <p className={styles.waits} role="status">{kept && isLive ? intl.formatMessage({ id: 'admin.logs.waits' }) : ''}</p>
            </>
          ) : (
            <>
              <p className={styles.note}>{query.until ? intl.formatMessage({ id: 'admin.logs.until' }, { time: formatIsoDateTime(intl, query.until) }) : intl.formatMessage({ id: 'admin.logs.still' })}</p>
              <Button
                variant="onPane"
                onPress={() => {
                  turn([]);
                  if (query.until) change({ until: null });
                }}
              >
                {intl.formatMessage({ id: 'admin.logs.newest' })}
              </Button>
            </>
          )}
        </div>
        {lines === null ? (
          logs.error ? (
            <AdminErrorAlert error={logs.error} onRetry={logs.retry} fills />
          ) : (
            <SkeletonList statusText={intl.formatMessage({ id: 'admin.logs.loading' })} onRetry={logs.retry} />
          )
        ) : isOff ? (
          <p className={styles.note}>{intl.formatMessage({ id: 'admin.logs.off' })}</p>
        ) : (
          <>
            {logs.failure ? <AdminErrorAlert error={logs.failure} /> : null}
            {lines.items.length === 0 ? (
              <p className={styles.note} role="status">{intl.formatMessage({ id: 'admin.logs.none' })}</p>
            ) : (
              <LogLines
                key={lines.key}
                lines={lines.items}
                names={names}
                search={query.search}
                isOld={logs.isOld}
                newer={kept ? countNewer(logs.lines?.items ?? [], kept.items) : 0}
                onScroll={(isAtTop) => setHeld((before) => (isAtTop ? null : (before ?? logs.lines)))}
              />
            )}
            {starts.length > 0 || lines.hasOlder ? (
              <nav className={styles.pages} aria-label={intl.formatMessage({ id: 'admin.logs.pages' })}>
                <Button variant="onPane" isDisabled={starts.length === 0} onPress={() => turn(starts.slice(0, -1))}>
                  {intl.formatMessage({ id: 'admin.logs.newer' })}
                </Button>
                <span role="status">{intl.formatMessage({ id: 'admin.logs.page' }, { page: starts.length + 1 })}</span>
                <Button variant="onPane" isDisabled={!lines.hasOlder || logs.isOld} onPress={() => turn([...starts, lines.items.at(-1)!.cursor])}>
                  {intl.formatMessage({ id: 'admin.logs.older' })}
                </Button>
              </nav>
            ) : null}
          </>
        )}
      </SectionPane>
    </AdminFrame>
  );
}

interface FiltersProps {
  readonly query: LogQuery;
  readonly speakers: readonly Speaker[];
  readonly onChange: (entries: Readonly<Record<string, string | null>>) => void;
}

function Filters({ query, speakers, onChange }: FiltersProps) {
  const intl = useIntl();
  return (
    <div className={styles.filters}>
      <WordSearch value={query.search ?? ''} onChange={(search) => onChange({ search })} />
      <Select
        label={intl.formatMessage({ id: 'admin.logs.source' })}
        value={query.speakerId ?? query.source ?? EVERYTHING}
        options={[
          { id: EVERYTHING, label: intl.formatMessage({ id: 'admin.logs.source.all' }) },
          ...SOURCES.map((id) => ({ id: id as string, label: intl.formatMessage({ id: id === 'speaker' ? 'admin.logs.source.speakers' : `admin.logs.source.${id}` }) })),
          ...speakers.map(({ id, name }) => ({ id, label: name })),
        ]}
        onChange={(id) => {
          const isPart = SOURCES.some((source) => source === id);
          onChange({ source: isPart ? id : null, speaker: isPart || id === EVERYTHING ? null : id });
        }}
      />
      <Select
        label={intl.formatMessage({ id: 'admin.logs.level' })}
        value={query.level}
        options={LEVELS.map((id) => ({ id, label: intl.formatMessage({ id: `admin.logs.level.${id}` }) }))}
        onChange={(level) => onChange({ level })}
      />
    </div>
  );
}

/** Holds what is typed; the page looks for it when the typing pauses. */
function WordSearch({ value, onChange }: { readonly value: string; readonly onChange: (value: string) => void }) {
  const intl = useIntl();
  const [text, setText] = useState(value);
  // The words can also change from outside: a reset, a link. What was typed itself comes back late, and is left alone.
  const [known, setKnown] = useState({ value, sent: value });
  if (known.value !== value) {
    setKnown({ value, sent: value });
    if (known.sent !== value) setText(value);
  }
  useEffect(() => {
    if (text.trim() === value) return undefined;
    const timer = window.setTimeout(() => {
      setKnown((now) => ({ ...now, sent: text.trim() }));
      onChange(text.trim());
    }, TYPING_MS);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only typing starts the wait again
  }, [text]);
  return (
    <SearchField
      label={intl.formatMessage({ id: 'admin.logs.search' })}
      value={text}
      onChange={setText}
      clearLabel={intl.formatMessage({ id: 'admin.logs.search.clear' })}
      className={styles.search}
    />
  );
}

interface ProblemsProps {
  readonly query: LogQuery;
  readonly names: ReadonlyMap<string, string>;
  readonly onChange: FiltersProps['onChange'];
}

const problemKey = ({ source, speakerId }: Pick<LogProblems, 'source' | 'speakerId'>) => speakerId ?? source;

/**
 * How many warnings and errors there were, for what the list is filtered to. A bar opens the list at its time, and
 * a name shows its lines; the same again takes that back.
 */
function Problems({ query, names, onChange }: ProblemsProps) {
  const { api } = useSession();
  const intl = useIntl();
  const { range, source, speakerId, until } = query;
  const counts = useAdminResource<LogCounts>(async (signal) =>
    api ? callApi(() => api.client.GET('/admin/logs/counts', { params: { query: { range } }, signal })) : noClient(),
  );
  const { data, refresh } = counts;
  usePollWhileVisible(refresh, COUNTS_POLL_MS);
  useRereadOnChange(range, refresh);
  const isShown = (item: Pick<LogEntry, 'source' | 'speakerId'>) => (speakerId ? item.speakerId === speakerId : !source || item.source === source);
  const items = data?.items.filter(isShown) ?? [];
  const steps = { hour: 60, day: 96, week: 84 }[range];
  const total = (kind: 'errors' | 'warnings') => Array.from({ length: items[0]?.[kind].length ?? steps }, (_, i) => items.reduce((all, item) => all + (item[kind][i] ?? 0), 0));
  const problems = worstSources(data ?? { items: [] });
  const chosen = problems.find((one) => problemKey(one) === (speakerId ?? source) && problemLevel(one) === query.level);
  const from = new Date(data?.from ?? 0).getTime();
  const stepMs = (data?.stepSeconds ?? 1) * 1000;
  const opened = until ? Math.round((Date.parse(until) - from) / stepMs) - 1 : -1;
  const whole = (value: number) => intl.formatNumber(value);
  return (
    <SectionPane
      title={intl.formatMessage({ id: 'admin.logs.problems' })}
      tool={
        <Segments
          label={intl.formatMessage({ id: 'admin.monitoring.range' })}
          value={range}
          options={RANGES.map((value) => ({ value, label: intl.formatMessage({ id: `admin.monitoring.range.${value}` }) }))}
          onChange={(value: MonitoringRange) => onChange({ range: value })}
        />
      }
    >
      {data?.available ? (
        <>
          <MonitoringChart
            title={intl.formatMessage({ id: 'admin.logs.problems.count' })}
            from={data.from}
            stepSeconds={data.stepSeconds}
            lines={[
              { name: intl.formatMessage({ id: 'admin.logs.problems.errors' }), values: total('errors') },
              { name: intl.formatMessage({ id: 'admin.logs.problems.warnings' }), values: total('warnings') },
            ]}
            format={whole}
            isCount
            isBars
            least={4}
            hint={intl.formatMessage({ id: 'admin.logs.problems.hint' })}
            opened={opened}
            onOpen={(step) => onChange({ until: step === opened ? null : new Date(from + (step + 1) * stepMs).toISOString() })}
          />
          {problems.length > 0 ? (
            <ToggleButtonGroup
              aria-label={intl.formatMessage({ id: 'admin.logs.problems.by' })}
              className={styles.chips ?? ''}
              selectedKeys={chosen ? [problemKey(chosen)] : []}
              onSelectionChange={(keys) => {
                const next = problems.find((one) => keys.has(problemKey(one)));
                onChange({
                  source: next && !next.speakerId ? next.source : null,
                  speaker: next?.speakerId ?? null,
                  level: next ? problemLevel(next) : null,
                });
              }}
            >
              {problems.map((one) => (
                <ToggleButton key={problemKey(one)} id={problemKey(one)} className={styles.chip ?? ''}>
                  {intl.formatMessage({ id: 'admin.logs.problems.of' }, { name: logSourceName(intl, one, names), errors: one.errors, warnings: one.warnings })}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          ) : null}
        </>
      ) : counts.error ? (
        <AdminErrorAlert error={counts.error} onRetry={() => void counts.reload()} fills />
      ) : (
        <SkeletonList statusText={intl.formatMessage({ id: 'admin.logs.loading' })} rows={2} onRetry={() => void counts.reload()} />
      )}
    </SectionPane>
  );
}
