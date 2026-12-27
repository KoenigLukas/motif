import { useEffect, useRef, useState, type Ref } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { type AuthSession, callApi, type MotifApiClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Button,
  ConfirmDialog,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
  type ConfirmDialogError,
} from '../../components';
import type { NormalizedApiError } from '../../errors';
import { MonitorIcon } from '../../icons';
import { ErrorNotice } from './ErrorNotice';
import { errorTextFor } from '../shared/errorText';
import { useLateNotice } from '../shared/useLateNotice';
import { SESSION_CAP, WHEN } from './profileText';
import styles from './Profile.module.css';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { useFocusRequest } from '../../hooks/useFocusRequest';

type Dialog = { readonly kind: 'current'; readonly session: AuthSession } | { readonly kind: 'others' };

type SessionsNotice =
  | { readonly kind: 'gone'; readonly error: NormalizedApiError }
  | { readonly kind: 'error'; readonly error: NormalizedApiError };

function deviceName(intl: IntlShape, session: AuthSession): string {
  return session.deviceLabel ?? intl.formatMessage({ id: 'profile.sessions.unknownDevice' });
}

export interface SessionsPaneProps {
  readonly api: MotifApiClient;
  readonly meId: string;
  /** The heading takes the focus when the page opens at this pane, and after a row has gone. */
  readonly headingRef: Ref<HTMLHeadingElement>;
  readonly focusHeading: () => void;
  /** Changes when something the page did may have ended sessions (a new password): the list is read again. */
  readonly reloadKey?: number;
}

/**
 * "Signed in on" (PA-8 to PA-10, E6, E18; FR-AUTH-016): the caller's sign-in sessions, at most five, with
 * Sign out on each and "All others". No stream event names a sign-in session, so the pane re-reads when
 * the window comes back (CD1 Q3).
 */
export function SessionsPane({ api, meId, headingRef, focusHeading, reloadKey = 0 }: SessionsPaneProps) {
  const { endLocalSession, refreshMe } = useSession();
  const intl = useIntl();
  const late = useLateNotice();
  const requestFocus = useFocusRequest();
  const resource = useResource(async (signal) => {
    const result = await callApi(() => api.client.GET('/me/sessions', { signal }));
    return result.ok
      ? {
          ...result,
          // Most recently refreshed first (PA-8).
          data: [...result.data.items].sort((a, b) =>
            b.lastRefreshedAt.localeCompare(a.lastRefreshedAt),
          ),
        }
      : result;
  });
  const { refresh } = resource;
  const shownCount = resource.state.status === 'ready' ? resource.state.data.length : null;
  // Live updates (CD2 section 6): `resync` re-reads the list; no event names a sign-in session,
  // so a `user` event for Me.id reads getMe and re-reads the list only if sessionCount changed.
  const listLive = useLiveRead({ resourceTypes: [], read: refresh });
  const countLive = useLiveRead({
    resourceTypes: ['user'],
    match: (event) => event.resourceId === meId,
    read: async () => {
      const result = await api.getMe();
      if (result.ok && shownCount !== null && result.data.sessionCount !== shownCount) {
        return refresh();
      }
      return result;
    },
  });
  const liveFailure = listLive.failure ?? countLive.failure;
  const liveRetry = listLive.failure ? listLive.retry : countLive.retry;
  const [pendingId, setPendingId] = useState<string | null>(null);
  const [notice, setNotice] = useState<SessionsNotice | null>(null);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [dialogError, setDialogError] = useState<ConfirmDialogError | null>(null);
  const [isConfirming, setIsConfirming] = useState(false);
  const noticeRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (reloadKey > 0) {
      void refresh();
    }
  }, [reloadKey, refresh]);

  // CD1 Q3: no stream event names a sign-in session, so re-read when the window comes back.
  useEffect(() => {
    const reread = () => {
      if (document.visibilityState !== 'hidden') {
        void refresh();
      }
    };
    window.addEventListener('focus', reread);
    document.addEventListener('visibilitychange', reread);
    return () => {
      window.removeEventListener('focus', reread);
      document.removeEventListener('visibilitychange', reread);
    };
  }, [refresh]);

  const handleFailure = (error: NormalizedApiError, notFoundMeansGone: boolean) => {
    // E6 and E18: show the real state again before offering anything else.
    void refresh();
    if (!late.isHere()) {
      late.tell({ variant: 'danger', title: errorTextFor(intl, error) });
      return;
    }
    // The row of an ended session goes, so its heading takes the focus; after another failure the button keeps it.
    const isGone = notFoundMeansGone && error.code === 'not_found';
    requestFocus(() => {
      if (isGone && noticeRef.current === null) focusHeading();
      return noticeRef.current;
    });
    setNotice(
      isGone
        ? { kind: 'gone', error }
        : { kind: 'error', error },
    );
  };

  const endOther = async (session: AuthSession) => {
    setNotice(null);
    setPendingId(session.id);
    try {
      const result = await callApi(() =>
        api.client.POST('/me/sessions/{authSessionId}/end', {
          params: { path: { authSessionId: session.id } },
        }),
      );
      if (result.ok) {
        void refreshMe();
        await refresh();
        late.tell({ variant: 'success', title: intl.formatMessage({ id: 'profile.sessions.ended' }) });
        // A4: the row with the trigger is gone; focus goes to the heading of the pane.
        if (late.isHere()) {
          focusHeading();
        }
      } else {
        handleFailure(result.error, true);
      }
    } finally {
      setPendingId(null);
    }
  };

  const closeDialog = () => {
    setDialog(null);
    setDialogError(null);
  };

  const confirm = async () => {
    if (!dialog || isConfirming) {
      return;
    }
    setNotice(null);
    setDialogError(null);
    setIsConfirming(true);
    try {
      if (dialog.kind === 'current') {
        const { session } = dialog;
        const result = await callApi(() =>
          api.client.POST('/me/sessions/{authSessionId}/end', {
            params: { path: { authSessionId: session.id } },
          }),
        );
        if (result.ok) {
          // The server cleared the cookies: same end as a sign-out (FR-AUTH-005).
          endLocalSession('signed_out');
          return;
        }
        if (result.error.code === 'not_found') {
          closeDialog();
          handleFailure(result.error, true);
          return;
        }
        void refresh();
        setDialogError({
          message: errorTextFor(intl, result.error),
          details: result.error.detailsText ?? undefined,
        });
        return;
      }
      const result = await callApi(() => api.client.POST('/me/sessions/end-others'));
      if (result.ok) {
        closeDialog();
        void refreshMe();
        await refresh();
        late.tell({ variant: 'success', title: intl.formatMessage({ id: 'profile.sessions.othersEnded' }) });
        // A4: the trigger is disabled now that no other session is left; focus goes to the heading.
        if (late.isHere()) {
          focusHeading();
        }
        return;
      }
      void refresh();
      setDialogError({
        message: errorTextFor(intl, result.error),
        details: result.error.detailsText ?? undefined,
      });
    } finally {
      setIsConfirming(false);
    }
  };

  const items = resource.state.status === 'ready' ? resource.state.data : [];
  const otherCount = items.filter((session) => !session.current).length;
  const isReady = resource.state.status === 'ready';
  const title = intl.formatMessage({ id: 'profile.sessions.title' });

  let content;
  if (resource.state.status === 'loading') {
    content = <SkeletonList statusText={intl.formatMessage({ id: 'profile.sessions.loading' })} rows={2} />;
  } else if (resource.state.status === 'error') {
    content = <ErrorNotice error={resource.state.error} onRetry={resource.retry} fills />;
  } else {
    content = (
      <>
        <SettingRows label={title}>
          {items.map((session) => {
            const name = deviceName(intl, session);
            const times = intl.formatMessage(
              { id: session.current ? 'profile.sessions.timesCurrent' : 'profile.sessions.times' },
              { time: intl.formatDate(session.lastRefreshedAt, WHEN) },
            );
            return (
              <SettingRow
                key={session.id}
                lead={<MonitorIcon />}
                leadTile
                title={name}
                note={times}
                end={
                  <Button
                    variant="secondary"
                    aria-label={intl.formatMessage({ id: 'profile.sessions.endSessionOn' }, { name })}
                    isPending={pendingId === session.id}
                    onPress={() => {
                      if (session.current) {
                        setDialog({ kind: 'current', session });
                      } else {
                        void endOther(session);
                      }
                    }}
                  >
                    {intl.formatMessage({ id: 'profile.sessions.endSession' })}
                  </Button>
                }
              />
            );
          })}
        </SettingRows>
        {isReady && otherCount === 0 ? (
          <p id="no-other-sessions" className={styles.soft}>
            {intl.formatMessage({ id: 'profile.sessions.noOthers' })}
          </p>
        ) : null}
        <p className={styles.soft}>
          {intl.formatMessage({ id: 'profile.sessions.note' }, { count: items.length, max: SESSION_CAP })}
        </p>
      </>
    );
  }

  return (
    <>
      <SectionPane
        title={title}
        headingRef={headingRef}
        headingId="profile-sessions"
        tool={
          <Button
            variant="quiet"
            isDisabled={!isReady || otherCount === 0}
            aria-label={intl.formatMessage({ id: 'profile.sessions.endOthers' })}
            aria-describedby={isReady && otherCount === 0 ? 'no-other-sessions' : undefined}
            onPress={() => setDialog({ kind: 'others' })}
          >
            {intl.formatMessage({ id: 'profile.sessions.allOthers' })}
          </Button>
        }
      >
        {notice?.kind === 'gone' ? (
          <ErrorNotice
            ref={noticeRef}
            error={notice.error}
            variant="info"
            title={intl.formatMessage({ id: 'profile.sessions.alreadyEnded' })}
          />
        ) : null}
        {notice?.kind === 'error' ? <ErrorNotice ref={noticeRef} error={notice.error} /> : null}
        {liveFailure && isReady ? <ErrorNotice error={liveFailure} onRetry={liveRetry} /> : null}
        {content}
      </SectionPane>
      <ConfirmDialog
        isOpen={dialog !== null}
        title={dialog?.kind === 'others' ? intl.formatMessage({ id: 'profile.sessions.endOthersTitle' }) : intl.formatMessage({ id: 'profile.sessions.endCurrentTitle' })}
        description={
          dialog?.kind === 'others'
            ? intl.formatMessage({ id: 'profile.sessions.otherDevices' }, { count: otherCount }) : intl.formatMessage({ id: 'profile.sessions.endCurrentBody' })
        }
        confirmLabel={intl.formatMessage({
          id: dialog?.kind === 'others' ? 'profile.sessions.endOthers' : 'profile.sessions.endSession',
        })}
        isConfirming={isConfirming}
        error={dialogError}
        onConfirm={() => void confirm()}
        onCancel={closeDialog}
      />
    </>
  );
}
