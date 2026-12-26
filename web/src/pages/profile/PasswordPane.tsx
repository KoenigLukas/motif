import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MotifApiClient } from '../../api';
import {
  Button,
  DialogFoot,
  DialogHead,
  DialogSurface,
  FormAlert,
  PasswordField,
  SectionPane,
  SettingRow,
  SettingRows,
} from '../../components';
import { LockIcon } from '../../icons';
import { SubmitErrorAlert } from '../account/AccountLayout';
import { PasswordChecks } from '../account/PasswordChecks';
import { errorTextFor } from '../shared/errorText';
import { useLateNotice } from '../shared/useLateNotice';
import { useRetryPause } from '../account/useRetryCountdown';
import { catalogueMessage, catalogueRecovery, type NormalizedApiError } from '../../errors';
import {
  accountText,
  asInterfaceDefect,
  newPasswordProblem,
  passwordFieldText,
} from '../account/accountRules';
import { ErrorNotice } from './ErrorNotice';
import styles from './Profile.module.css';
import { useFocusRequest } from '../../hooks/useFocusRequest';

type PasswordField = 'current' | 'password' | 'confirm';
type PasswordErrors = Partial<Record<PasswordField, string>>;

const FIELD_ORDER: readonly PasswordField[] = ['current', 'password', 'confirm'];

export interface PasswordPaneProps {
  readonly api: MotifApiClient;
  /** Called after changeMyPassword answered 204 or failed in a way that may have changed state. */
  readonly onReread: () => void;
}

/**
 * "Password" of /profile (CD1 PA-5, E1 to E4, E18; FR-APP-005, FR-APP-006, FR-APP-011, FR-AUTH-007,
 * FR-AUTH-010): a row that opens the dialog with the form. All three fields are cleared after every
 * attempt (S1). A wrong current password stays in the dialog and never ends the session (E2).
 */
export function PasswordPane({ api, onReread }: PasswordPaneProps) {
  const intl = useIntl();
  const text = accountText(intl);
  const requestFocus = useFocusRequest();
  const pauseId = useId();
  const pause = useRetryPause({ onEnd: () => requestFocus(() => currentRef.current) });
  const [current, setCurrent] = useState('');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [errors, setErrors] = useState<PasswordErrors>({});
  const [body, setBody] = useState<string | undefined>();
  const [details, setDetails] = useState<string | undefined>();
  const [submitError, setSubmitError] = useState<NormalizedApiError | null>(null);
  const [isOpen, setIsOpen] = useState(false);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const late = useLateNotice();
  const checksId = useId();

  const currentRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmRef = useRef<HTMLInputElement>(null);
  const formAlertRef = useRef<HTMLDivElement>(null);
  const submitAlertRef = useRef<HTMLDivElement>(null);
  const fieldRef = (field: PasswordField) =>
    ({ current: currentRef, password: passwordRef, confirm: confirmRef })[field].current;

  // The first field takes the focus when the dialog opens.
  useEffect(() => {
    if (isOpen) {
      currentRef.current?.focus();
    }
  }, [isOpen]);

  const close = () => {
    setIsOpen(false);
    setCurrent('');
    setPassword('');
    setConfirm('');
    setErrors({});
    setBody(undefined);
    setDetails(undefined);
    setSubmitError(null);
  };

  const open = () => {
    // A pause outlives the closed dialog (E19); one that ran out meanwhile has nothing left to say.
    if (!pause.isPaused) {
      pause.clear();
    }
    setIsOpen(true);
  };

  const clearError = (field: PasswordField) => setErrors((previous) => (previous[field] ? { ...previous, [field]: undefined } : previous));

  const errorCount = FIELD_ORDER.filter((field) => errors[field]).length;

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (isSubmitting || pause.isPaused) {
      return;
    }
    pause.clear();
    setSubmitError(null);
    setBody(undefined);
    setDetails(undefined);

    // E1: client-side checks; nothing is sent and focus moves to the first invalid field (A15).
    const clientErrors: PasswordErrors = {};
    if (current === '') {
      clientErrors.current = intl.formatMessage({ id: 'profile.password.currentRequired' });
    }
    const passwordProblem = newPasswordProblem(intl, password);
    if (passwordProblem) {
      clientErrors.password = passwordProblem;
    }
    if (confirm === '') {
      clientErrors.confirm = text.confirmRequired;
    } else if (confirm !== password) {
      clientErrors.confirm = text.mismatch;
    }
    const firstInvalid = FIELD_ORDER.find((field) => clientErrors[field]);
    if (firstInvalid) {
      setErrors(clientErrors);
      requestFocus(() => fieldRef(firstInvalid));
      return;
    }

    const currentPassword = current;
    const newPassword = password;
    // S1: all three fields are cleared on every attempt.
    setCurrent('');
    setPassword('');
    setConfirm('');
    setErrors({});
    setIsSubmitting(true);
    try {
      const result = await callApi(() =>
        api.client.POST('/me/password', { body: { currentPassword, newPassword } }),
      );
      if (result.ok) {
        close();
        late.tell({ variant: 'success', title: intl.formatMessage({ id: 'profile.password.changed' }) });
        onReread();
        return;
      }
      const { error } = result;
      if (!late.isHere()) {
        // The page was left while the request ran: the dialog is gone, so the failure is told as a toast.
        late.tell({ variant: 'danger', title: errorTextFor(intl, error) });
        return;
      }
      if (pause.handle(error)) {
        requestFocus(() => submitAlertRef.current);
        return;
      }
      if (error.code === 'wrong_password') {
        setErrors({ current: catalogueMessage(intl, 'wrong_password') });
        setBody(catalogueRecovery(intl, 'wrong_password') ?? undefined);
        setDetails(error.detailsText ?? undefined);
        requestFocus(() => currentRef.current);
        return;
      }
      if (error.code === 'password_policy') {
        setErrors({ password: text.passwordPolicy });
        setBody(catalogueRecovery(intl, 'password_policy') ?? undefined);
        setDetails(error.detailsText ?? undefined);
        requestFocus(() => passwordRef.current);
        return;
      }
      if (error.code === 'validation_failed') {
        const mapped: PasswordErrors = {};
        for (const field of error.details.fields ?? []) {
          if (field.field === '/currentPassword') {
            mapped.current = intl.formatMessage({ id: 'profile.password.currentRequired' });
          } else if (field.field === '/newPassword') {
            mapped.password = passwordFieldText(intl, field.problem);
          }
        }
        const first = FIELD_ORDER.find((field) => mapped[field]);
        if (first) {
          setErrors(mapped);
          setDetails(error.detailsText ?? undefined);
          requestFocus(() => fieldRef(first));
          return;
        }
        // C9: a validation problem on no field of this form is an interface defect.
        setSubmitError(asInterfaceDefect(error));
        requestFocus(() => submitAlertRef.current);
        return;
      }
      // E18 and the common rows: the old password may or may not have changed, so re-read.
      if (error.kind === 'network' || error.code === 'internal_error') {
        onReread();
      }
      setSubmitError(error);
      requestFocus(() => submitAlertRef.current);
    } finally {
      setIsSubmitting(false);
    }
  };

  const title = intl.formatMessage({ id: 'profile.password.title' });
  return (
    <SectionPane title={title}>
      <SettingRows label={title}>
        <SettingRow
          lead={<LockIcon />}
          leadTile
          title={intl.formatMessage({ id: 'profile.password.submit' })}
          onPress={open}
        />
      </SettingRows>
      <DialogSurface
        isOpen={isOpen}
        isDismissable={false}
        isKeyboardDismissDisabled={isSubmitting}
        onOpenChange={(open) => {
          if (!open && !isSubmitting) {
            close();
          }
        }}
      >
        <DialogHead title={intl.formatMessage({ id: 'profile.password.submit' })} onClose={close} isCloseDisabled={isSubmitting} />
        {!pause.message && submitError ? <ErrorNotice ref={submitAlertRef} error={submitError} /> : null}
        <SubmitErrorAlert ref={submitAlertRef} id={pauseId} pause={pause} />
        <FormAlert ref={formAlertRef} count={errorCount} body={body} details={details} />
        <form className={styles.form} onSubmit={(event) => void handleSubmit(event)} noValidate>
          <PasswordField
            ref={currentRef}
            label={intl.formatMessage({ id: 'profile.password.current' })}
            name="currentPassword"
            isRequired
            toggleLabel={intl.formatMessage({ id: 'profile.password.showCurrent' })}
            autoComplete="current-password"
            value={current}
            onChange={(value) => { setCurrent(value); clearError("current"); }}
            error={errors.current}
          />
          <PasswordField
            ref={passwordRef}
            label={intl.formatMessage({ id: 'profile.password.new' })}
            name="newPassword"
            isRequired
            toggleLabel={intl.formatMessage({ id: 'profile.password.showNew' })}
            aria-describedby={checksId}
            autoComplete="new-password"
            value={password}
            onChange={(value) => { setPassword(value); clearError("password"); }}
            error={errors.password}
          />
          <PasswordChecks id={checksId} value={password} />
          <PasswordField
            ref={confirmRef}
            label={intl.formatMessage({ id: 'profile.password.confirm' })}
            name="confirmPassword"
            isRequired
            toggleLabel={intl.formatMessage({ id: 'profile.password.showConfirm' })}
            autoComplete="new-password"
            mustMatch={password}
            value={confirm}
            onChange={(value) => { setConfirm(value); clearError("confirm"); }}
            error={errors.confirm}
          />
          <p className={styles.soft}>{intl.formatMessage({ id: 'profile.password.otherDevices' })}</p>
          <DialogFoot>
            <Button type="button" variant="secondary" onPress={close} isDisabled={isSubmitting}>
              {intl.formatMessage({ id: 'common.action.cancel' })}
            </Button>
            <Button
              type="submit"
              variant="primary"
              isPending={isSubmitting}
              isDisabled={pause.isPaused}
              aria-describedby={pause.isPaused ? pauseId : undefined}
            >
              {intl.formatMessage({ id: 'profile.password.submit' })}
            </Button>
          </DialogFoot>
        </form>
      </DialogSurface>
    </SectionPane>
  );
}
