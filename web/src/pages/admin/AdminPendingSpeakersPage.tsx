import { useServerNow } from '../../hooks/useTimers';
import { useEffect, useId, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, callWithApi, noClient, type PendingSpeaker, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  ConfirmDialog,
  EmptyState,
  EntityIcon,
  Fingerprint,
  Link,
  Message,
  SectionPane,
  SettingRow,
  SettingRows,
  useToast,
} from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { AdminErrorAlert, AdminFrame, AdminListState, useAdminResource } from './adminShared';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './AdminPendingSpeakers.module.css';
import {
  AdminPendingSpeakersSheet,
  type AdoptSheetResult,
} from './AdminPendingSpeakersSheet';
import { errorTextFor } from '../shared/errorText';
import { useResource } from '../../hooks/useResource';
import { useLiveRead } from '../../hooks/useLiveRead';

interface PendingData {
  readonly items: readonly PendingSpeaker[];
  readonly serverControlFingerprint: string;
}

/** After this long the "Connecting" message gives way to the plain wait text (Q6). */
export const CONNECTING_MS = 60_000;

function clock(intl: IntlShape, iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? iso : intl.formatTime(date, { timeStyle: 'short' });
}

function shortIdentity(identity: string): string {
  return `${identity.slice(0, 15)}…`;
}

/** What the row adds about the pairing code, only when it is not simply good: waiting, or maybe over (E9). */
function codeNote(intl: IntlShape, row: PendingSpeaker, now: number): string {
  if (row.pairingCodeExpiresAt === null) {
    return ` · ${intl.formatMessage({ id: 'admin.pending.codeWaiting' })}`;
  }
  // Display hint only; the server decides expiry (E9).
  if (new Date(row.pairingCodeExpiresAt).getTime() < now) {
    return ` · ${intl.formatMessage({ id: 'admin.pending.codeMaybeExpired' })}`;
  }
  return '';
}

/**
 * Confirmation after a successful adoption (AD-6, Q6): "Connecting" for 60 seconds, then the wait text;
 * "is online" once getSpeaker says so. Kept until dismissed; focus moves to it when it appears.
 */
function AdoptedNotice({ speaker, onDismiss }: { speaker: Speaker; onDismiss: () => void }) {
  const { api } = useSession();
  const intl = useIntl();
  const ref = useRef<HTMLDivElement>(null);
  const [connectingOver, setConnectingOver] = useState(false);
  const detail = useResource<Speaker>(async (signal) => {
    return callWithApi(api, (api) => callApi(() =>
      api.client.GET('/speakers/{speakerId}', {
        params: { path: { speakerId: speaker.id } },
        signal,
      }),
    ));
  });
  useLiveRead({
    resourceTypes: ['speaker'],
    match: (event) => event.resourceId === undefined || event.resourceId === speaker.id,
    read: detail.refresh,
  });
  useEffect(() => {
    ref.current?.focus();
    const timer = window.setTimeout(() => setConnectingOver(true), CONNECTING_MS);
    return () => window.clearTimeout(timer);
  }, []);

  const online = detail.state.status === 'ready' ? detail.state.data.online : speaker.online;
  const title = intl.formatMessage(
    {
      id: online
        ? 'admin.pending.addedOnline'
        : connectingOver
          ? 'admin.pending.addedWaiting'
          : 'admin.pending.addedConnecting',
    },
    { name: speaker.name },
  );

  return (
    <div ref={ref} tabIndex={-1} className={styles.notice}>
      <Alert variant="success" title={title} onDismiss={onDismiss} />
      <Link variant="inline" href={`/speakers/${speaker.id}`}>
        {intl.formatMessage({ id: 'admin.pending.openSpeaker' })}
      </Link>
    </div>
  );
}

/**
 * /admin/pending-speakers (CD3 adopt-speaker, AD-1 to AD-9). The page reads listPendingSpeakers itself because
 * the shell's view holds only the count and not the rows or serverControlFingerprint; both views re-read on the
 * same pendingSpeaker events, so the Administration badge stays the shell's.
 */
export function AdminPendingSpeakersPage() {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const countId = useId();

  const pending = useAdminResource<PendingData>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/pending-speakers', { signal }));
    return result.ok
      ? {
          ...result,
          data: {
            items: result.data.items,
            serverControlFingerprint: result.data.serverControlFingerprint,
          },
        }
      : result;
  });
  const live = useLiveRead({
    resourceTypes: ['pendingSpeaker', 'rights'],
    read: pending.refresh,
  });

  const [adoptTarget, setAdoptTarget] = useState<PendingSpeaker | null>(null);
  const [rejectTarget, setRejectTarget] = useState<PendingSpeaker | null>(null);
  const [isRejecting, setIsRejecting] = useState(false);
  const [rejectError, setRejectError] = useState<NormalizedApiError | null>(null);
  const [notice, setNotice] = useState<{ text: string; speakerId?: string } | null>(null);
  const [adopted, setAdopted] = useState<Speaker | null>(null);
  const now = useServerNow(30_000);

  const rows = pending.data?.items ?? [];
  const fingerprint = pending.data?.serverControlFingerprint ?? '';
  const isGone = adoptTarget !== null && pending.data !== null && !rows.some((row) => row.id === adoptTarget.id);

  // The row left through an event while the reject dialog is open: E4 inside the dialog (live-updates).
  const isRejectGone =
    rejectTarget !== null &&
    !isRejecting &&
    pending.data !== null &&
    !rows.some((row) => row.id === rejectTarget.id);

  /** E4: says so, and links to the speaker when it exists by now (the other administrator adopted it). */
  function showNotPending(speakerId: string | undefined) {
    setNotice({ text: intl.formatMessage({ id: 'admin.pending.notPending' }) });
    if (!api || !speakerId) {
      return;
    }
    void callApi(() =>
      api.client.GET('/speakers/{speakerId}', { params: { path: { speakerId } } }),
    ).then((result) => {
      if (result.ok) {
        setNotice((current) =>
          current?.text === intl.formatMessage({ id: 'admin.pending.notPending' }) ? { ...current, speakerId } : current,
        );
      }
    });
  }

  function handleSheetResult(result: AdoptSheetResult) {
    setAdoptTarget(null);
    switch (result.kind) {
      case 'adopted':
        setNotice(null);
        setAdopted(result.speaker ?? null);
        break;
      case 'not_pending':
        showNotPending(adoptTarget?.id);
        break;
      case 'not_found':
        setNotice({ text: intl.formatMessage({ id: 'admin.pending.notFound' }) });
        break;
      case 'forbidden':
        // E6: refresh rights; the administration area then shows "Page not found" in place.
        void refreshMe();
        return;
    }
    void pending.reload(true);
  }

  async function reject() {
    const target = rejectTarget;
    if (!api || !target || isRejecting) {
      return;
    }
    setIsRejecting(true);
    setRejectError(null);
    const result = await callApi(() =>
      api.client.POST('/pending-speakers/{speakerId}/reject', {
        params: { path: { speakerId: target.id } },
      }),
    );
    setIsRejecting(false);
    if (result.ok) {
      setRejectTarget(null);
      if (pending.data) {
        pending.setData({
          ...pending.data,
          items: pending.data.items.filter((row) => row.id !== target.id),
        });
      }
      addToast({
        variant: 'success',
        title: intl.formatMessage(
          { id: 'admin.pending.rejectedToast' },
          { name: target.placeholderName },
        ),
      });
      return;
    }
    const failure = result.error;
    if (failure.code === 'forbidden') {
      setRejectTarget(null);
      void refreshMe();
      return;
    }
    if (failure.code === 'speaker_not_pending' || failure.code === 'not_found') {
      setRejectTarget(null);
      if (failure.code === 'not_found') {
        setNotice({ text: intl.formatMessage({ id: 'admin.pending.notFound' }) });
      } else {
        showNotPending(target.id);
      }
      void pending.reload(true);
      return;
    }
    setRejectError(failure);
    void pending.reload(true);
  }

  const waitingId = `${countId}-waiting`;
  const keyId = `${countId}-key`;

  return (
    <AdminFrame current="pending-speakers">
      {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
      {adopted ? (
        <AdoptedNotice key={adopted.id} speaker={adopted} onDismiss={() => setAdopted(null)} />
      ) : null}
      {notice ? (
        <Message
          variant="warning"
          title={notice.text}
          action={
            notice.speakerId
              ? {
                  label: intl.formatMessage({ id: 'admin.pending.openSpeaker' }),
                  onPress: () => void navigate(`/speakers/${notice.speakerId}`),
                }
              : undefined
          }
          onDismiss={() => setNotice(null)}
        />
      ) : null}
      <AdminListState
        loadingText={intl.formatMessage({ id: 'admin.pending.loading' })}
        error={pending.error}
        isLoading={pending.isLoading}
        onRetry={() => void pending.reload()}
      >
        {pending.data ? (
          <div className={styles.panes}>
            <SectionPane title={intl.formatMessage({ id: 'admin.pending.waiting' })} headingId={waitingId}>
              {rows.length === 0 ? (
                <EmptyState
                  title={intl.formatMessage({ id: 'admin.pending.emptyTitle' })}
                  body={intl.formatMessage({ id: 'admin.pending.emptyBody' })}
                />
              ) : (
                <>
                  <p id={countId} className={vhStyles.visuallyHidden}>
                    {intl.formatMessage({ id: 'admin.pending.count' }, { count: rows.length })}
                  </p>
                  <SettingRows labelledBy={waitingId}>
                    {rows.map((row) => (
                      <SettingRow
                        key={row.id}
                        lead={<EntityIcon kind="speaker" size="md" />}
                        title={row.placeholderName}
                        note={
                          <>
                            {row.address}
                            {' · '}
                            {intl.formatMessage({ id: 'admin.pending.since' }, { time: clock(intl, row.firstSeenAt) })}
                            {codeNote(intl, row, now)}
                          </>
                        }
                        end={
                          <span className={styles.rowActions}>
                            <Button
                              variant="secondary"
                              aria-label={intl.formatMessage(
                                { id: 'admin.pending.rejectLabel' },
                                { name: row.placeholderName },
                              )}
                              onPress={() => {
                                setRejectError(null);
                                setRejectTarget(row);
                              }}
                            >
                              {intl.formatMessage({ id: 'admin.pending.reject' })}
                            </Button>
                            <Button
                              variant="primary"
                              aria-label={intl.formatMessage(
                                { id: 'admin.pending.addLabel' },
                                { name: row.placeholderName },
                              )}
                              onPress={() => setAdoptTarget(row)}
                            >
                              {intl.formatMessage({ id: 'admin.pending.add' })}
                            </Button>
                          </span>
                        }
                      />
                    ))}
                  </SettingRows>
                </>
              )}
            </SectionPane>
            <SectionPane title={intl.formatMessage({ id: 'admin.pending.keyTitle' })} headingId={keyId}>
              <Fingerprint
                value={fingerprint}
                copyLabel={intl.formatMessage({ id: 'admin.pending.copyServerKey' })}
                className={styles.key}
              />
              <p className={styles.hint}>{intl.formatMessage({ id: 'admin.pending.keyHint' })}</p>
            </SectionPane>
          </div>
        ) : null}
      </AdminListState>
      {adoptTarget && pending.data ? (
        <AdminPendingSpeakersSheet
          target={adoptTarget}
          serverControlFingerprint={fingerprint}
          isGone={isGone}
          onClose={() => setAdoptTarget(null)}
          onResult={handleSheetResult}
        />
      ) : null}
      <ConfirmDialog
        isOpen={rejectTarget !== null}
        title={intl.formatMessage(
          { id: 'admin.pending.rejectTitle' },
          { name: rejectTarget?.placeholderName ?? '' },
        )}
        description={
          rejectTarget
            ? intl.formatMessage(
                { id: 'admin.pending.rejectDescription' },
                {
                  address: rejectTarget.address,
                  identity: shortIdentity(rejectTarget.nodeIdentity),
                },
              )
            : ''
        }
        confirmLabel={intl.formatMessage({
          id: isRejecting ? 'admin.pending.rejecting' : 'admin.pending.rejectSpeaker',
        })}
        cancelLabel={intl.formatMessage({
          id: isRejectGone ? 'common.action.close' : 'common.action.cancel',
        })}
        blockedAlert={isRejectGone ? { title: intl.formatMessage({ id: 'admin.pending.notPending' }) } : null}
        isConfirming={isRejecting}
        error={
          rejectError
            ? { message: errorTextFor(intl, rejectError), details: apiErrorTexts(intl, rejectError).detailsText ?? undefined }
            : null
        }
        onConfirm={() => {
          void reject();
        }}
        onCancel={() => {
          setRejectTarget(null);
          setRejectError(null);
        }}
      />
    </AdminFrame>
  );
}
