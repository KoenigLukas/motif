import { useState } from 'react';
import { callApi, noClient, type LogEntry } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { usePollWhileVisible } from '../../hooks/usePollWhileVisible';
import { useRereadOnChange } from '../../hooks/useRereadOnChange';
import { useSession } from '../../session/SessionContext';
import { useAdminResource } from './adminShared';
import type { LogQuery } from './logText';

const PAGE_LINES = 100;
/** New lines come this often: soon enough to watch something happen. */
const LIVE_MS = 3000;

interface Lines {
  /** The page they are. */
  readonly key: string;
  readonly items: readonly LogEntry[];
  readonly hasOlder: boolean;
  readonly available: boolean;
}

/**
 * One page of the lines that match, newest first: the newest one, or the one before the line `before`. While
 * `isLive`, it is read again and again. A changed query or page keeps the old lines until its answer is there
 * (`isOld`).
 */
export function useLogs(query: LogQuery, before: string | undefined, isLive: boolean) {
  const { api } = useSession();
  const { range, source, speakerId, level, search } = query;
  const key = JSON.stringify([range, source, speakerId, level, search, before]);
  const [failure, setFailure] = useState<NormalizedApiError | null>(null);

  const page = useAdminResource<Lines>(async (signal) => {
    const result = api
      ? await callApi(() =>
          api.client.GET('/admin/logs', {
            params: {
              query: {
                range,
                level,
                limit: PAGE_LINES,
                ...(speakerId ? { speakerId } : source ? { source } : {}),
                ...(search ? { search } : {}),
                ...(before ? { before } : {}),
              },
            },
            signal,
          }),
        )
      : await noClient();
    if (!signal.aborted) setFailure(result.ok ? null : result.error);
    return result.ok ? { ...result, data: { key, items: result.data.items, hasOlder: result.data.more, available: result.data.available } } : result;
  });
  const { refresh, reload, data } = page;

  useRereadOnChange(key, refresh);
  usePollWhileVisible(refresh, LIVE_MS, isLive);

  return { lines: data, error: page.error, failure, isOld: data !== null && data.key !== key, retry: () => void reload() };
}
