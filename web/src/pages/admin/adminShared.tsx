import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { useNavigate } from 'react-router';
import { callApi, serverNow, type ApiResult, type MotifApiClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  ErrorAlert,
  PageHeader,
  SkeletonList,
  TabBar,
  useToast,
  type TabBarItem,
} from '../../components';
import type { MessageId } from '../../i18n';
import { useIntl, type IntlShape } from 'react-intl';
import {
  catalogueMessage,
  catalogueRecovery,
  type NormalizedApiError,
} from '../../errors';
import { formatIsoDateTime } from '../shared/format';
import { useResource, type RefreshResult } from '../../hooks/useResource';
import styles from './AdminPages.module.css';

/** Texts that override the 5.3 catalogue for one operation (accessibility.md M4, flow E12, E13). */
export function adminText(intl: IntlShape, key: 'userGone' | 'invitationNotRevocable'): string {
  return intl.formatMessage({
    id: key === 'userGone' ? 'admin.shared.userGone' : 'admin.shared.invitationNotRevocable',
  });
}


/** "Expires Nov 20, 2026, 10:23 AM (24 hours)": the expiry of a freshly issued link, with its lifetime. */
export function describeExpiry(
  intl: IntlShape,
  expiresAt: string,
  now: number = serverNow(),
): string {
  const date = formatIsoDateTime(intl, expiresAt);
  const hours = Math.round((new Date(expiresAt).getTime() - now) / 3_600_000);
  if (!Number.isFinite(hours) || hours <= 0) {
    return intl.formatMessage({ id: 'admin.shared.expires' }, { date });
  }
  if (hours >= 48 && hours % 24 === 0) {
    return intl.formatMessage({ id: 'admin.shared.expiresDays' }, { date, days: hours / 24 });
  }
  return intl.formatMessage({ id: 'admin.shared.expiresHours' }, { date, hours });
}

export interface AdminResource<T> {
  readonly data: T | null;
  readonly error: NormalizedApiError | null;
  readonly isLoading: boolean;
  /** Reloads; a silent reload keeps the data on screen and ignores a failure. */
  readonly reload: (silent?: boolean) => Promise<void>;
  /** The silent read with its result, for the live re-read views (no loading state). */
  readonly refresh: () => Promise<RefreshResult<T>>;
  /** Replaces the data with a server-confirmed value and supersedes any read in flight. */
  readonly setData: (data: T) => void;
}

/**
 * The shared resource hook (../shared/useResource.ts) in the shape the administration pages
 * use. The newest read wins, so a stale reload can never overwrite a fresher answer (D-7).
 */
export function useAdminResource<T>(
  load: (signal: AbortSignal) => Promise<ApiResult<T>>,
): AdminResource<T> {
  const { state, retry, refresh, setData } = useResource(load);
  const reload = useCallback(
    async (silent = false) => {
      if (silent) {
        await refresh();
      } else {
        retry();
      }
    },
    [refresh, retry],
  );
  return {
    data: state.status === 'ready' ? state.data : null,
    error: state.status === 'error' ? state.error : null,
    isLoading: state.status === 'loading',
    reload,
    refresh,
    setData,
  };
}

/** True for the failures after which the server may or may not have applied the change (E18). */
export function isUncertainFailure(error: NormalizedApiError): boolean {
  return error.kind === 'network' || error.code === 'internal_error';
}

/**
 * E8: an administrator operation answered 403 forbidden. The session client re-reads getMe
 * (the Administration entry goes away); the page leaves /admin/* for /speakers with the notice.
 */
export function useLeaveOnForbidden() {
  const navigate = useNavigate();
  const { addToast } = useToast();
  const intl = useIntl();
  return useCallback(() => {
    addToast({
      variant: 'danger',
      title: catalogueMessage(intl, 'forbidden'),
      body: catalogueRecovery(intl, 'forbidden') ?? undefined,
    });
    void navigate('/rooms', { replace: true });
  }, [addToast, navigate, intl]);
}

export interface AdminErrorAlertProps {
  readonly error: NormalizedApiError;
  readonly message?: string;
  readonly onRetry?: () => void;
  readonly onDismiss?: () => void;
  /** The content failed to load (`ErrorAlert`). */
  readonly fills?: boolean;
  readonly className?: string;
}

/** Danger alert for a failed load or action: plain-English message, recovery, collapsed Details. */
export function AdminErrorAlert({ message, ...rest }: AdminErrorAlertProps) {
  return <ErrorAlert title={message} {...rest} />;
}

export interface AdminListStateProps {
  readonly loadingText: string;
  readonly error: NormalizedApiError | null;
  readonly isLoading: boolean;
  readonly onRetry: () => void;
  readonly children: ReactNode;
}

/** Loading skeletons (A21) and the load error with Retry around a list. */
export function AdminListState({ loadingText, error, isLoading, onRetry, children }: AdminListStateProps) {
  if (isLoading) {
    return <SkeletonList statusText={loadingText} onRetry={onRetry} />;
  }
  if (error) {
    return <AdminErrorAlert error={error} onRetry={onRetry} fills />;
  }
  return <>{children}</>;
}

export type AdminAreaId = 'users' | 'invitations' | 'user-groups' | 'pending-speakers' | 'libraries' | 'monitoring' | 'spotify';

/** What the last read said, per session client, so the tab does not come and go from page to page. */
const spotifyEnabled = new WeakMap<MotifApiClient, boolean>();

export function rememberSpotifyEnabled(api: MotifApiClient, enabled: boolean): void {
  spotifyEnabled.set(api, enabled);
}

/** Whether the server runs with the Spotify experiment; false until it has said so, and after a failed read. */
export function useSpotifyEnabled(): boolean {
  const { api } = useSession();
  const [enabled, setEnabled] = useState(() => (api ? (spotifyEnabled.get(api) ?? false) : false));
  useEffect(() => {
    if (!api) {
      return;
    }
    const controller = new AbortController();
    void callApi(() => api.client.GET('/spotify', { signal: controller.signal })).then((result) => {
      if (!controller.signal.aborted && result.ok) {
        rememberSpotifyEnabled(api, result.data.enabled);
        setEnabled(result.data.enabled);
      }
    });
    return () => controller.abort();
  }, [api]);
  return enabled;
}

/**
 * The areas as tabs at every width; a narrow row scrolls sideways with the current tab in view. The count of
 * waiting speakers sits on "New speakers": when it cannot be read the badge is missing (E15) and the page of that
 * tab offers Retry. The count is read again whenever the window regains focus.
 */
export function AdminSubNav({ current }: { readonly current: AdminAreaId }) {
  const { pendingCount, pendingSpeakersError, refreshPendingSpeakers } = useSession();
  const intl = useIntl();
  const countUnavailable = pendingSpeakersError !== null;
  const hasSpotify = useSpotifyEnabled();
  useEffect(() => {
    if (!countUnavailable) {
      return;
    }
    const retry = () => {
      void refreshPendingSpeakers();
    };
    window.addEventListener('focus', retry);
    return () => window.removeEventListener('focus', retry);
  }, [countUnavailable, refreshPendingSpeakers]);
  const tab = (id: AdminAreaId, href: string, labelId: MessageId): TabBarItem => ({
    href,
    label: intl.formatMessage({ id: labelId }),
    isCurrent: current === id,
  });
  const items: TabBarItem[] = [
    tab('users', '/admin/users', 'admin.nav.users'),
    tab('invitations', '/admin/invitations', 'admin.nav.invitations'),
    tab('user-groups', '/admin/user-groups', 'admin.nav.userGroups'),
    {
      ...tab('pending-speakers', '/admin/pending-speakers', 'admin.nav.pendingSpeakers'),
      ...(countUnavailable
        ? {}
        : { badge: { count: pendingCount, label: intl.formatMessage({ id: 'admin.nav.pendingCountLabel' }) } }),
    },
    tab('libraries', '/admin/libraries', 'admin.nav.libraries'),
    tab('monitoring', '/admin/monitoring', 'admin.nav.monitoring'),
    ...(hasSpotify ? [tab('spotify', '/admin/spotify', 'admin.nav.spotify')] : []),
  ];
  return <TabBar label={intl.formatMessage({ id: 'admin.nav.label' })} items={items} />;
}

export interface AdminFrameProps {
  readonly current: AdminAreaId;
  /** The one main action of the area, for example "Invite". */
  readonly action?: ReactNode;
  readonly children: ReactNode;
}

/** What every administration area shares: the title, the main action and the tabs; the area's own parts follow. */
export function AdminFrame({ current, action, children }: AdminFrameProps) {
  const intl = useIntl();
  return (
    <div className={styles.stack}>
      <PageHeader title={intl.formatMessage({ id: 'admin.hub.title' })} action={action} className={styles.frameHeader} />
      <AdminSubNav current={current} />
      {children}
    </div>
  );
}
