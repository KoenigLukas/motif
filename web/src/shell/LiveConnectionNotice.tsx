import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { Message, useToast, type AlertProps } from '../components';
import { catalogueMessage, errorCodeDetails, networkErrorTitle } from '../errors';
import type { LiveConnection, LiveStatus } from '../live';

/** Why live updates are interrupted (live-updates flow E4, E6, E8 to E10). */
type InterruptionKind = 'network' | 'watchdog' | 'offline' | 'rateLimited' | 'serverError';

type NoticeView =
  | { readonly state: 'hidden' | 'tooManyTabs' | 'interfaceDefect' }
  | { readonly state: 'interrupted'; readonly kind: InterruptionKind };

/**
 * Maps the connection status to the message (CD2 live-updates.md section 7, E3 to E10). Hidden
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

/** The words of the message, without its Retry. */
function wordsFor(intl: IntlShape, view: NoticeView): Pick<AlertProps, 'variant' | 'title' | 'body' | 'details'> | null {
  switch (view.state) {
    case 'hidden':
      return null;
    case 'tooManyTabs':
      return {
        variant: 'warning',
        title: intl.formatMessage({ id: 'errors.liveUpdatesPaused.tooManyTabsMessage' }),
        body: intl.formatMessage({ id: 'errors.liveUpdatesPaused.tooManyTabsBody' }),
        details: errorCodeDetails(intl, 'too_many_streams'),
      };
    case 'interfaceDefect':
      return { variant: 'danger', title: catalogueMessage(intl, 'origin_rejected') };
    case 'interrupted':
      return view.kind === 'rateLimited' || view.kind === 'serverError'
        ? {
            variant: 'danger',
            title: intl.formatMessage({
              id: `errors.liveUpdatesPaused.${view.kind === 'rateLimited' ? 'rateLimitedMessage' : 'serverErrorMessage'}`,
            }),
            body: intl.formatMessage({ id: 'errors.liveUpdatesPaused.body' }),
            details: errorCodeDetails(intl, view.kind === 'rateLimited' ? 'rate_limited' : 'internal_error'),
          }
        : {
            variant: 'danger',
            title: networkErrorTitle(intl),
            body: intl.formatMessage({
              id: view.kind === 'offline' ? 'errors.liveUpdatesPaused.offlineBody' : 'errors.liveUpdatesPaused.body',
            }),
          };
  }
}

/**
 * Tells in the row of messages that live updates are interrupted (CD2 live-updates.md section 7, D-277).
 * A request that fails meanwhile for want of the server joins this message (`groupToasts`). Retry makes one attempt
 * and shows that it runs until the attempt is decided; "Live updates are back." follows, also when the message was closed.
 */
export function LiveConnectionNotice({ connection }: { readonly connection: LiveConnection }) {
  const intl = useIntl();
  const { addToast } = useToast();
  const subscribe = useCallback(
    (onChange: () => void) => connection.subscribe({ onStatus: onChange }),
    [connection],
  );
  const status = useSyncExternalStore(subscribe, connection.getStatus, connection.getStatus);
  const [retrying, setRetrying] = useState(false);
  const previousRef = useRef<LiveStatus>(status);
  const recoveredText = intl.formatMessage({ id: 'errors.liveUpdatesPaused.recoveredMessage' });

  useEffect(
    () =>
      connection.subscribe({
        onStatus: (next) => {
          const previous = previousRef.current;
          previousRef.current = next;
          if (next.state !== 'connecting' && next.state !== 'refreshing') {
            setRetrying(false);
          }
          if (previous.noticeShown && !next.noticeShown && next.state === 'open') {
            addToast({ id: 'live-updates-back', variant: 'success', title: recoveredText });
          }
        },
      }),
    [connection, addToast, recoveredText],
  );

  const view = noticeViewFor(status);
  const words = wordsFor(intl, view);
  if (words === null) {
    return null;
  }
  return (
    <Message
      {...words}
      action={
        view.state === 'interfaceDefect'
          ? undefined
          : {
              label: intl.formatMessage({ id: 'common.action.retry' }),
              isPending: retrying,
              onPress: () => {
                setRetrying(true);
                connection.retry();
              },
            }
      }
    />
  );
}
