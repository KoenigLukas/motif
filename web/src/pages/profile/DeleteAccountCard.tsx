import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useId, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MotifApiClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Button,
  ConfirmDialog,
  PasswordField,
  SectionPane,
  SettingRow,
  SettingRows,
  type ConfirmDialogError,
} from '../../components';
import { catalogueMessage, catalogueRecovery } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import { useRetryPause } from '../account/useRetryCountdown';
import { SubmitErrorAlert } from '../account/AccountLayout';
import { useFocusRequest } from '../../hooks/useFocusRequest';

export interface DeleteAccountCardProps {
  readonly api: MotifApiClient;
  /** The server says the caller is an administrator (E5): the page re-reads getMe and says why. */
  readonly onAdministratorRefused: () => void;
  /** A failure that may have changed state (E18): the page re-reads getMe. */
  readonly onReread: () => void;
  /** The user became an administrator while the page was open (P6): the card goes, an open dialog stays. */
  readonly isForbidden?: boolean;
}

/**
 * Self-deletion of a standard user, the last row of the profile (CD1 PA-6, PA-7, E2, E5; FR-APP-003,
 * FR-APP-007, FR-AUTH-013). The row is there only while Me.isAdmin is false, so administrators never
 * have it in the DOM. The confirmation dialog asks for the current password (S1: cleared on
 * every submit).
 */
export function DeleteAccountCard({
  api,
  onAdministratorRefused,
  onReread,
  isForbidden = false,
}: DeleteAccountCardProps) {
  const { endLocalSession } = useSession();
  const intl = useIntl();
  const requestFocus = useFocusRequest();
  const { focusMainHeading } = useFocusHelpers();
  const [isOpen, setIsOpen] = useState(false);
  const [password, setPassword] = useState('');
  const [fieldError, setFieldError] = useState<string | undefined>();
  const [dialogError, setDialogError] = useState<ConfirmDialogError | null>(null);
  const [isConfirming, setIsConfirming] = useState(false);
  const passwordRef = useRef<HTMLInputElement>(null);
  const pauseId = useId();
  const pause = useRetryPause();

  const close = () => {
    setIsOpen(false);
    setPassword('');
    setFieldError(undefined);
    setDialogError(null);
  };

  const open = () => {
    // A pause outlives the closed dialog (E19); one that ran out meanwhile has nothing left to say.
    if (!pause.isPaused) {
      pause.clear();
    }
    setIsOpen(true);
  };

  const confirm = async () => {
    if (isConfirming || pause.isPaused) {
      return;
    }
    if (password === '') {
      setFieldError(intl.formatMessage({ id: 'profile.password.currentRequired' }));
      setDialogError(null);
      requestFocus(() => passwordRef.current);
      return;
    }
    const currentPassword = password;
    setPassword('');
    setFieldError(undefined);
    setDialogError(null);
    setIsConfirming(true);
    try {
      const result = await callApi(() =>
        api.client.POST('/me/delete', { body: { currentPassword } }),
      );
      if (result.ok) {
        // The server cleared the cookies; drop all state and open /signin (FR-AUTH-013).
        endLocalSession('signed_out');
        return;
      }
      const { error } = result;
      if (pause.handle(error)) {
        requestFocus(() => passwordRef.current);
        return;
      }
      if (error.code === 'wrong_password') {
        setFieldError(catalogueMessage(intl, 'wrong_password'));
        setDialogError({ message: catalogueRecovery(intl, 'wrong_password') ?? catalogueMessage(intl, 'wrong_password'), details: error.detailsText ?? undefined });
        requestFocus(() => passwordRef.current);
        return;
      }
      if (error.code === 'administrator_self_delete') {
        close();
        onAdministratorRefused();
        return;
      }
      if (error.kind === 'network' || error.code === 'internal_error') {
        onReread();
      }
      setDialogError({
        message: errorTextFor(intl, error),
        details: error.detailsText ?? undefined,
      });
    } finally {
      setIsConfirming(false);
    }
  };

  const passwordField = (
    <PasswordField
      ref={passwordRef}
      label={intl.formatMessage({ id: 'profile.password.current' })}
      name="currentPassword"
      isRequired
      toggleLabel={intl.formatMessage({ id: 'profile.password.showCurrent' })}
      autoComplete="current-password"
      value={password}
      onChange={(value) => {
        setPassword(value);
        setFieldError(undefined);
      }}
      error={fieldError}
    />
  );

  // P2, P6: when the right to delete was removed (the user became an administrator) the row and
  // its button leave the DOM, but an open dialog stays the same mounted dialog: the typed text,
  // caret and focus are kept, and the submit is replaced by the forbidden alert.
  const title = intl.formatMessage({ id: 'profile.delete.title' });
  return (
    <>
      {isForbidden ? null : (
        <SectionPane aria-label={title}>
          <SettingRows label={title}>
            <SettingRow
              title={title}
              end={
                <Button variant="destructiveQuiet" aria-label={title} onPress={open}>
                  {intl.formatMessage({ id: 'profile.delete.action' })}
                </Button>
              }
            />
          </SettingRows>
        </SectionPane>
      )}
      <ConfirmDialog
        isOpen={isOpen}
        title={intl.formatMessage({ id: 'profile.delete.dialogTitle' })}
        description={intl.formatMessage({ id: 'profile.delete.consequence' })}
        confirmLabel={intl.formatMessage({ id: 'profile.delete.title' })}
        cancelLabel={intl.formatMessage({
          id: isForbidden ? 'common.action.close' : 'common.action.cancel',
        })}
        isConfirming={isConfirming}
        error={pause.message ? null : dialogError}
        isConfirmDisabled={pause.isPaused}
        confirmDescribedBy={pause.isPaused ? pauseId : undefined}
        blockedAlert={
          isForbidden
            ? {
                title: catalogueMessage(intl, 'forbidden'),
                body: catalogueRecovery(intl, 'forbidden') ?? undefined,
              }
            : null
        }
        onConfirm={() => void confirm()}
        onCancel={() => {
          close();
          if (isForbidden) {
            // The opener is gone: focus goes to the screen's h1 (N6).
            focusMainHeading();
          }
        }}
      >
        <SubmitErrorAlert id={pauseId} pause={pause} />
        {passwordField}
      </ConfirmDialog>
    </>
  );
}
