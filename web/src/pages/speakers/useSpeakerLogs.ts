import { useEffect, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, noClient, type components } from '../../api';
import { useSession } from '../../session/SessionContext';
import type { NormalizedApiError } from '../../errors';
import type { LogLine } from './SpeakerLogList';

type RawLine = components['schemas']['SpeakerLogLines']['lines'][number];

/** Local time with seconds; a line that is not from today shows its date first (SK-25). */
function lineTime(intl: IntlShape, iso: string, now: Date = new Date()): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toDateString() === now.toDateString()
    ? intl.formatTime(date, { timeStyle: 'medium' })
    : intl.formatDate(date, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      });
}

function toLogLines(intl: IntlShape, lines: readonly RawLine[]): LogLine[] {
  return lines.map((line) => ({
    time: lineTime(intl, line.receivedAt),
    level: line.level,
    message: line.text,
  }));
}

export type LogsState =
  | { readonly status: 'loading' }
  | { readonly status: 'error'; readonly error: NormalizedApiError }
  | { readonly status: 'ready'; readonly lines: LogLine[] };

/**
 * The stored log lines of a speaker (CD3 SK-24 to SK-28, E12, E13), for administrators. No event exists for logs:
 * they change only on `load` (Refresh or a new line count). A newer request or leaving the page drops the read in
 * flight. `isGone` is set when the speaker is gone (404) or the administrator right is (403). Lines are held in
 * component state only.
 */
export function useSpeakerLogs(speakerId: string, initialLimit: string) {
  const { api } = useSession();
  const intl = useIntl();
  // The read to make: a new object (a higher `round`) starts a new read in the effect below.
  const [request, setRequest] = useState({ limit: initialLimit, round: 0 });
  const [logs, setLogs] = useState<LogsState>({ status: 'loading' });
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState<NormalizedApiError | null>(null);
  const [isGone, setIsGone] = useState(false);

  /** Event handlers: show the pending state, then ask the effect for a new read. */
  function load(count: string, initial: boolean) {
    if (initial) {
      setLogs({ status: 'loading' });
    } else {
      setRefreshing(true);
    }
    setRefreshError(null);
    setRequest((previous) => ({ limit: count, round: previous.round + 1 }));
  }

  useEffect(() => {
    const abort = new AbortController();
    void (async () => {
      const result = api
        ? await callApi(() =>
            api.client.GET('/speakers/{speakerId}/logs', {
              params: { path: { speakerId }, query: { limit: Number(request.limit) } },
              signal: abort.signal,
            }),
          )
        : noClient();
      if (abort.signal.aborted) {
        return;
      }
      setRefreshing(false);
      if (result.ok) {
        setLogs({ status: 'ready', lines: toLogLines(intl, result.data.lines) });
        return;
      }
      const error = result.error;
      if (error.kind !== 'network' && error.status === 404) {
        setIsGone(true);
      } else if (error.kind !== 'network' && error.status === 403) {
        // Administrator rights are checked again (FR-APP-015): no log text stays, and Me is
        // re-read (by the API client on every 403) so the route guard shows "Page not found" (SK-28, E12).
        setLogs({ status: 'error', error });
        setRefreshError(null);
        setIsGone(true);
      } else {
        // On a refresh the lines already shown stay (E13) and the select keeps the chosen count.
        setLogs((previous) => (previous.status === 'ready' ? previous : { status: 'error', error }));
        setRefreshError(error);
      }
    })();
    return () => abort.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intl only formats the lines
  }, [api, speakerId, request]);

  return { logs, limit: request.limit, refreshing, refreshError, isGone, load };
}
