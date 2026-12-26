import { createContext, useContext, useEffect, useRef } from 'react';
import type { ApiResult } from '../api';
import type { ResourceType } from './changeEvent';
import type { ResourceEvent, RereadViewRegistry } from './rereadScheduler';

/**
 * Carries the app's re-read scheduler (C2.6 provides it). Without a provider the hook is a
 * no-op, so pages work unchanged where there is no live stream (LU-10, tests).
 */
export const LiveUpdatesContext = createContext<RereadViewRegistry | null>(null);

export interface UseLiveReloadOptions {
  /** The resource types the view shows. Read once per mount; change the component key to change it. */
  readonly resourceTypes: readonly ResourceType[];
  /** Whether an event applies to this view; default any id (see RereadView.match). */
  readonly match?: (event: ResourceEvent) => boolean;
  /** The view's silent read, for example `useResource(...).refresh`: no loading state (N1). */
  readonly refresh: () => Promise<ApiResult<unknown> | boolean>;
  /** The retry after a failed background read failed too (T9); show the page's own alert. */
  readonly onFailure?: () => void;
}

/** Registers the view with the scheduler while it is mounted. */
export function useLiveReload(options: UseLiveReloadOptions): void {
  const registry = useContext(LiveUpdatesContext);
  const latest = useRef(options);
  useEffect(() => {
    latest.current = options;
  });
  const typesKey = options.resourceTypes.join(',');

  useEffect(() => {
    if (registry === null) {
      return undefined;
    }
    const handle = registry.register({
      resourceTypes: typesKey === '' ? [] : (typesKey.split(',') as ResourceType[]),
      match: (event) => latest.current.match?.(event) ?? true,
      read: () => latest.current.refresh(),
      onFailure: () => latest.current.onFailure?.(),
    });
    return () => handle.unregister();
  }, [registry, typesKey]);
}
