import { useEffect, useId, useRef, useState } from 'react';
import { callApi, type Invitation, noClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Button,
  ConfirmDialog,
  EmptyState,
  Message,
  SecretDialog,
  SectionPane,
  SettingRow,
  SettingRows,
  TextField,
  useToast,
} from '../../components';
import { MailIcon, PlusIcon } from '../../icons';
import { useIntl, type IntlShape } from 'react-intl';
import { apiErrorTexts, catalogueMessage, type NormalizedApiError } from '../../errors';
import type { MessageId } from '../../i18n';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './AdminPages.module.css';
import {
  adminText,
  AdminErrorAlert,
  AdminFrame,
  AdminListState,
  describeExpiry,
  useAdminResource,
  useLeaveOnForbidden,
} from './adminShared';
import { errorTextFor } from '../shared/errorText';
import { formatIsoDateTime } from '../shared/format';
import { SETUP_PATH, useSetupPage } from '../shared/useSetupPage';
import { useLiveRead } from '../../hooks/useLiveRead';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useFocusRequest } from '../../hooks/useFocusRequest';

/** `InvitationCreate.note` holds at most this many characters. */
const NOTE_MAX = 100;

interface IssuedInvitation {
  readonly link: string;
  readonly expiresAt: string;
}

const NOTE_LABEL: Record<Invitation['state'], MessageId> = {
  valid: 'admin.invitations.noteValid',
  redeemed: 'admin.invitations.noteRedeemed',
  expired: 'admin.invitations.noteExpired',
  revoked: 'admin.invitations.noteRevoked',
};

const STATE_LABEL: Record<Invitation['state'], MessageId> = {
  valid: 'admin.invitations.stateValid',
  redeemed: 'admin.invitations.stateRedeemed',
  expired: 'admin.invitations.stateExpired',
  revoked: 'admin.invitations.stateRevoked',
};

/** "until Dec 29, from Lena": what the row says about the invitation besides its state. */
function noteText(intl: IntlShape, invitation: Invitation): string {
  const by = invitation.createdBy
    ? invitation.createdBy.username
    : intl.formatMessage({ id: 'admin.invitations.deletedUser' });
  const redeemedBy = invitation.redeemedBy
    ? invitation.redeemedBy.username
    : intl.formatMessage({ id: 'admin.invitations.deletedUser' });
  return intl.formatMessage(
    { id: NOTE_LABEL[invitation.state] },
    {
      by,
      who: redeemedBy,
      expires: formatIsoDateTime(intl, invitation.expiresAt),
      created: formatIsoDateTime(intl, invitation.createdAt),
    },
  );
}

/**
 * The address of the setup page (ADR 0149) for someone who does not trust motif yet. Null on any port but the
 * default HTTPS one: only there does the setup page answer over plain HTTP under the same name.
 */
export function setupAddress({ hostname, port }: Pick<Location, 'hostname' | 'port'>): string | null {
  return port === '' ? `http://${hostname}${SETUP_PATH}` : null;
}

/**
 * /admin/invitations: list (newest first), issue with the link shown once, and revoke
 * (CD1 admin-invitations.html, PA-18 to PA-20, E13, E14, E17, E18). The link is kept in this
 * component's memory only; Done, leaving the page or a reload discards it (FR-APP-012, S3).
 */
export function AdminInvitationsPage() {
  const { api } = useSession();
  const { addToast } = useToast();
  const intl = useIntl();
  const leave = useLeaveOnForbidden();
  const countId = useId();

  const invitations = useAdminResource<readonly Invitation[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/invitations', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const { error, reload } = invitations;
  // Live updates (CD2 section 6): only the list is re-read. The one-time link dialog (`issued`)
  // is local state that no event, reconnect or resync touches (N5, P4).
  const live = useLiveRead({ resourceTypes: ['invitation'], read: invitations.refresh });

  const [isAsking, setIsAsking] = useState(false);
  const [note, setNote] = useState('');
  const [isIssuing, setIsIssuing] = useState(false);
  const [issued, setIssued] = useState<IssuedInvitation | null>(null);
  const [issueError, setIssueError] = useState<NormalizedApiError | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<Invitation | null>(null);
  const [isRevoking, setIsRevoking] = useState(false);
  const [revokeError, setRevokeError] = useState<NormalizedApiError | null>(null);
  const issueButtonRef = useRef<HTMLButtonElement>(null);
  const noteFieldRef = useRef<HTMLInputElement>(null);
  const noticeRef = useRef<HTMLDivElement>(null);
  const requestFocus = useFocusRequest();
  const { focusAfterDialog } = useFocusHelpers();

  const isForbidden = error?.code === 'forbidden';
  const hasSetupPage = useSetupPage();
  const setup = hasSetupPage ? setupAddress(window.location) : null;
  useEffect(() => {
    if (isForbidden) {
      leave();
    }
  }, [isForbidden, leave]);

  function askForNote() {
    setNote('');
    setIssueError(null);
    setNotice(null);
    setIsAsking(true);
  }

  async function issueInvitation() {
    if (!api || isIssuing) {
      return;
    }
    setIsIssuing(true);
    setIssueError(null);
    const written = note.trim();
    const result = await callApi(() => api.client.POST('/invitations', written === '' ? {} : { body: { note: written } }));
    setIsIssuing(false);
    if (!result.ok) {
      if (result.error.code === 'forbidden') {
        setIsAsking(false);
        leave();
        return;
      }
      setIssueError(result.error);
      // E18: the invitation may exist although the answer was lost; show the real list.
      void reload(true);
      return;
    }
    setIsAsking(false);
    setIssued({ link: result.data.link, expiresAt: result.data.expiresAt });
    void reload(true);
  }

  async function revokeInvitation() {
    const target = revokeTarget;
    if (!api || !target || isRevoking) {
      return;
    }
    setIsRevoking(true);
    setRevokeError(null);
    const result = await callApi(() =>
      api.client.POST('/invitations/{invitationId}/revoke', {
        params: { path: { invitationId: target.id } },
      }),
    );
    setIsRevoking(false);
    if (result.ok) {
      setRevokeTarget(null);
      const current = invitations.data ?? [];
      invitations.setData(current.map((row) => (row.id === target.id ? result.data : row)));
      // A4: the Revoke button is gone; focus goes to the page's heading.
      requestFocus(() => mainHeading());
      addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.invitations.revokedToast' }) });
      return;
    }
    const { error: failure } = result;
    if (failure.code === 'forbidden') {
      setRevokeTarget(null);
      leave();
      return;
    }
    if (failure.code === 'invitation_invalid') {
      // E13: redeemed or expired in the meantime; the re-read shows the new badge.
      setRevokeTarget(null);
      setNotice(adminText(intl, 'invitationNotRevocable'));
      requestFocus(() => noticeRef.current ?? issueButtonRef.current);
      void reload(true);
      return;
    }
    if (failure.code === 'not_found') {
      // E14: the invitation is gone.
      setRevokeTarget(null);
      setNotice(catalogueMessage(intl, 'not_found'));
      requestFocus(() => noticeRef.current ?? issueButtonRef.current);
      void reload(true);
      return;
    }
    // E18: keep the dialog with the error; re-read so a revoke that did succeed shows.
    setRevokeError(failure);
    void reload(true);
  }

  const rows = invitations.data ?? [];

  return (
    <AdminFrame
      current="invitations"
      action={
        <Button
          ref={issueButtonRef}
          variant="primary"
          onPress={askForNote}
        >
          <PlusIcon />
          {intl.formatMessage({ id: 'admin.invitations.issue' })}
        </Button>
      }
    >
      {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
      {notice ? (
        <Message ref={noticeRef} focusable variant="warning" title={notice} onDismiss={() => setNotice(null)} />
      ) : null}
      {issued ? (
        <SecretDialog
          title={intl.formatMessage({ id: 'admin.invitations.issuedHeading' })}
          label={intl.formatMessage({ id: 'admin.invitations.linkLabel' })}
          value={issued.link}
          copyLabel={intl.formatMessage({ id: 'admin.invitations.copyLink' })}
          warning={intl.formatMessage({ id: 'admin.invitations.linkWarning' })}
          onDone={() => {
            setIssued(null);
            // A4: focus goes to the button that issues a new invitation, once the page behind the dialog takes focus
            // again (the button of the empty state, which may have opened it, is gone).
            focusAfterDialog(() => issueButtonRef.current);
          }}
        >
          <p className={styles.cardText}>{describeExpiry(intl, issued.expiresAt)}</p>
          {setup ? (
            <p className={styles.cardText}>
              {intl.formatMessage({ id: 'admin.invitations.setupStep' }, { address: setup })}
            </p>
          ) : null}
        </SecretDialog>
      ) : null}
      <AdminListState
        loadingText={intl.formatMessage({ id: 'admin.invitations.loading' })}
        error={isForbidden ? null : error}
        isLoading={invitations.isLoading || isForbidden}
        onRetry={() => void reload()}
      >
        {invitations.data ? (
          rows.length === 0 ? (
            <EmptyState
              icon={<MailIcon />}
              title={intl.formatMessage({ id: 'admin.invitations.emptyTitle' })}
              body={intl.formatMessage({ id: 'admin.invitations.emptyBody' })}
              action={{
                label: intl.formatMessage({ id: 'admin.invitations.issue' }),
                onPress: askForNote,
              }}
            />
          ) : (
            <SectionPane aria-label={intl.formatMessage({ id: 'admin.invitations.title' })}>
              <p id={countId} className={vhStyles.visuallyHidden}>
                {intl.formatMessage({ id: 'admin.invitations.count' }, { count: rows.length })}
              </p>
              <SettingRows label={intl.formatMessage({ id: 'admin.invitations.title' })}>
                {rows.map((row) => (
                  <SettingRow
                    key={row.id}
                    lead={<MailIcon />}
                    leadTile
                    title={row.note ?? intl.formatMessage({ id: STATE_LABEL[row.state] })}
                    note={row.note === undefined ? noteText(intl, row) : `${intl.formatMessage({ id: STATE_LABEL[row.state] })} · ${noteText(intl, row)}`}
                    tone={row.state === 'valid' ? undefined : 'quiet'}
                    end={
                      row.state === 'valid' ? (
                        <Button
                          variant="secondary"
                          aria-label={
                            row.note === undefined
                              ? intl.formatMessage({ id: 'admin.invitations.revokeAria' }, { date: formatIsoDateTime(intl, row.createdAt) })
                              : intl.formatMessage({ id: 'admin.invitations.revokeNoted' }, { note: row.note })
                          }
                          onPress={() => {
                            setRevokeError(null);
                            setRevokeTarget(row);
                          }}
                        >
                          {intl.formatMessage({ id: 'admin.invitations.revoke' })}
                        </Button>
                      ) : undefined
                    }
                  />
                ))}
              </SettingRows>
            </SectionPane>
          )
        ) : null}
      </AdminListState>
      <ConfirmDialog
        isOpen={isAsking}
        title={intl.formatMessage({ id: 'admin.invitations.askTitle' })}
        description={intl.formatMessage({ id: 'admin.invitations.askBody' })}
        confirmLabel={intl.formatMessage({ id: 'admin.invitations.askConfirm' })}
        confirmVariant="primary"
        isConfirming={isIssuing}
        error={
          issueError
            ? { message: errorTextFor(intl, issueError), details: apiErrorTexts(intl, issueError).detailsText ?? undefined }
            : null
        }
        initialFocusRef={noteFieldRef}
        onConfirm={() => void issueInvitation()}
        onCancel={() => setIsAsking(false)}
      >
        <TextField
          ref={noteFieldRef}
          label={intl.formatMessage({ id: 'admin.invitations.noteLabel' })}
          help={intl.formatMessage({ id: 'admin.invitations.noteHelp' })}
          value={note}
          onChange={setNote}
          isDisabled={isIssuing}
          maxLength={NOTE_MAX}
          autoComplete="off"
        />
      </ConfirmDialog>
      <ConfirmDialog
        isOpen={revokeTarget !== null}
        title={intl.formatMessage({ id: 'admin.invitations.revokeTitle' })}
        description={intl.formatMessage({ id: 'admin.invitations.revokeBody' })}
        confirmLabel={intl.formatMessage({ id: 'admin.invitations.revokeConfirm' })}
        isConfirming={isRevoking}
        error={
          revokeError
            ? {
                message: errorTextFor(intl, revokeError),
                details: apiErrorTexts(intl, revokeError).detailsText ?? undefined,
              }
            : null
        }
        onConfirm={() => {
          void revokeInvitation();
        }}
        onCancel={() => {
          setRevokeTarget(null);
          setRevokeError(null);
        }}
      />
    </AdminFrame>
  );
}
