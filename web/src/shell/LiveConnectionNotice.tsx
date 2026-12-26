import { mainHeading } from '../hooks/useFocusHelpers';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import {
  ConnectionNotice,
  type ConnectionNoticeKind,
  type ConnectionNoticeState,
} from '../components';
import type { LiveConnection, LiveStatus } from '../live';

/** How long the "Live updates are back." text stays in the polite region when focus is elsewhere. */
export const RECOVERED_ANNOUNCE_MS = 5_000;

type Recovery = null | 'announce' | 'focused';

export interface LiveConnectionNoticeProps {
  readonly connection: LiveConnection;
  readonly className?: string;
}

interface NoticeView {
  readonly state: ConnectionNoticeState;
  readonly kind?: ConnectionNoticeKind;
}

/**
 * Maps the connection status to the notice (CD2 live-updates.md section 7, E3 to E10). Hidden
 * until the notice flag is set (T6). A 5xx without the internal_error code is E8, not E6.
 * E5 (database_unavailable) is the readiness gate, never this notice.
 */
export function noticeViewFor(status: LiveStatus): NoticeView {
  if (!status.noticeShown) {
    return { state: 'hidden' };
  }
  // E7: after origin_rejected there is no retry loop, so a later offline or network fact must
  // not turn the notice into a text with Retry (autoRetry stays false until close and start).
  if (!status.autoRetry) {
    return { state: 'interfaceDefect' };
  }
  switch (status.lastFailure?.kind) {
    case 'too_many_streams':
      return { state: 'tooManyTabs' };
    case 'origin_rejected':
      return { state: 'interfaceDefect' };
    case 'watchdog':
      return { state: 'interrupted', kind: status.waitingForOnline ? 'offline' : 'watchdog' };
    case 'offline':
      return { state: 'interrupted', kind: 'offline' };
    case 'rate_limited':
      return { state: 'interrupted', kind: status.waitingForOnline ? 'offline' : 'rateLimited' };
    case 'server_error':
      return {
        state: 'interrupted',
        kind: status.waitingForOnline
          ? 'offline'
          : status.lastFailure?.code === 'internal_error'
            ? 'serverError'
            : 'network',
      };
    default:
      return { state: 'interrupted', kind: status.waitingForOnline ? 'offline' : 'network' };
  }
}

function focusInsideNotice(): boolean {
  const region = document.querySelector('[data-connection-notice]');
  return region !== null && region.contains(document.activeElement);
}

/**
 * The shell's Connection status notice (N2, N6): one polite region before `<main>`. Retry makes
 * one attempt and shows its loading state until the attempt is decided; recovery follows the
 * single rule of section 7 (focus inside: "Live updates are back." with Dismiss; otherwise one
 * announcement and the notice goes).
 */
export function LiveConnectionNotice({ connection, className }: LiveConnectionNoticeProps) {
  const subscribe = useCallback(
    (onChange: () => void) => connection.subscribe({ onStatus: onChange }),
    [connection],
  );
  const status = useSyncExternalStore(subscribe, connection.getStatus, connection.getStatus);
  const [recovery, setRecovery] = useState<Recovery>(null);
  const [retrying, setRetrying] = useState(false);
  const previousRef = useRef<LiveStatus>(status);

  useEffect(
    () =>
      connection.subscribe({
        onStatus: (next) => {
          const previous = previousRef.current;
          previousRef.current = next;
          if (next.state !== 'connecting' && next.state !== 'refreshing') {
            setRetrying(false);
          }
          if (next.noticeShown || next.state === 'closed') {
            setRecovery(null);
            return;
          }
          if (previous.noticeShown && next.state === 'open') {
            setRecovery(focusInsideNotice() ? 'focused' : 'announce');
          }
        },
      }),
    [connection],
  );

  useEffect(() => {
    if (recovery !== 'announce') {
      return undefined;
    }
    const timer = window.setTimeout(() => setRecovery(null), RECOVERED_ANNOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [recovery]);

  const view: NoticeView = recovery !== null ? { state: 'recovered' } : noticeViewFor(status);

  return (
    <ConnectionNotice
      state={view.state}
      kind={view.kind}
      retrying={retrying}
      focusInside={recovery === 'focused'}
      onRetry={() => {
        setRetrying(true);
        connection.retry();
      }}
      onDismiss={() => {
        setRecovery(null);
        mainHeading()?.focus();
      }}
      onFocusLeave={() => setRecovery(null)}
      className={className}
    />
  );
}
