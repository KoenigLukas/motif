import { createElement, type ReactElement, type ReactNode } from 'react';
import type { LiveEvent } from './changeEvent';
import type { LiveListener, LiveOpenedInfo, LiveState, LiveStatus } from './connection';
import {
  createRereadScheduler,
  type RereadScheduler,
  type RereadSchedulerOptions,
  type RereadSource,
} from './rereadScheduler';
import { LiveUpdatesContext } from './useLiveReload';

/** A source that tests push into; same listener shape as a LiveConnection. */
export interface FakeLiveSource extends RereadSource {
  emit(event: Exclude<LiveEvent, { type: 'signed_out' }>): void;
  opened(info?: Partial<LiveOpenedInfo>): void;
  status(state: LiveState): void;
}

export function createFakeLiveSource(): FakeLiveSource {
  const listeners = new Set<LiveListener>();
  return {
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    emit(event) {
      for (const listener of [...listeners]) {
        listener.onEvent?.(event);
      }
    },
    status(state) {
      const full: LiveStatus = {
        state,
        noticeShown: false,
        lastFailure: null,
        waitingForOnline: false,
        autoRetry: true,
      };
      for (const listener of [...listeners]) {
        listener.onStatus?.(full);
      }
    },
    opened(info) {
      const full: LiveOpenedInfo = {
        firstOpen: false,
        afterNotice: false,
        afterVisibleRecovery: false,
        reloadDue: false,
        ...info,
      };
      for (const listener of [...listeners]) {
        listener.onOpened?.(full);
      }
    },
  };
}

export interface TestLiveUpdates {
  readonly source: FakeLiveSource;
  readonly scheduler: RereadScheduler;
  /** Wraps a page under test: `render(ui, { wrapper: live.Provider })`. */
  readonly Provider: (props: { children?: ReactNode }) => ReactElement;
  /** Pushes `resource_changed` (or `resource_deleted`) for a page test. */
  changed(resourceType: Extract<LiveEvent, { resourceType: string }>['resourceType'], resourceId?: string): void;
  deleted(resourceType: Extract<LiveEvent, { resourceType: string }>['resourceType'], resourceId?: string): void;
  resync(): void;
  dispose(): void;
}

/** A real scheduler fed by a fake source, so page tests can push events without a stream. */
export function createTestLiveUpdates(
  options?: Partial<Omit<RereadSchedulerOptions, 'source'>>,
): TestLiveUpdates {
  const source = createFakeLiveSource();
  const scheduler = createRereadScheduler({ ...options, source });
  return {
    source,
    scheduler,
    Provider: ({ children }) =>
      createElement(LiveUpdatesContext.Provider, { value: scheduler }, children),
    changed: (resourceType, resourceId) =>
      source.emit({ type: 'resource_changed', resourceType, resourceId, id: undefined }),
    deleted: (resourceType, resourceId) =>
      source.emit({ type: 'resource_deleted', resourceType, resourceId, id: undefined }),
    resync: () => source.emit({ type: 'resync', origin: 'server', id: undefined }),
    dispose: () => scheduler.dispose(),
  };
}
