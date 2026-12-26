import { useId, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useSession } from '../../session/SessionContext';
import { FormAlert, PasswordField, TextField } from '../../components';
import { catalogueRecovery } from '../../errors';
import accountStyles from './Account.module.css';
import { AccountLayout, AccountSubmit, AccountWayOut, ResetCodeScreen, SubmitErrorAlert, focusAfterPause } from './AccountLayout';
import {
  accountText,
  asInterfaceDefect,
  newPasswordPairProblems,
  passwordFieldText,
} from './accountRules';
import { NewPasswordFields } from './NewPasswordFields';
import { useAccountForm, type FieldErrors } from './useAccountForm';
import { useRetryPause } from './useRetryCountdown';
import { mapFieldProblems } from '../shared/useNameDescriptionDialog';

type RecoverField = 'username' | 'resetCode' | 'newPassword' | 'confirm';

const FIELD_ORDER: readonly RecoverField[] = ['username', 'resetCode', 'newPassword', 'confirm'];
const POINTERS = {
  '/username': 'username',
  '/resetCode': 'resetCode',
  '/newPassword': 'newPassword',
} as const;

/**
 * /recover: recovery with the reset code (CD1: flows/signup-and-recovery.md SR-7 to SR-9,
 * E1, E4, E6 to E10; wireframes/accounts/recover.html). Success ends every session of the
 * account on the server and shows the new reset code once; no session is created.
 */
export function RecoverPage() {
  const { api } = useSession();
  const intl = useIntl();
  const text = accountText(intl);
  const [{ field: { username: usernameRef, resetCode: resetCodeRef, newPassword: newPasswordRef, confirm: confirmRef }, submit: submitRef, formAlert: formAlertRef, submitAlert: submitAlertRef }, form] =
    useAccountForm(FIELD_ORDER);
  const { values } = form;
  const pauseId = useId();
  const pause = useRetryPause({
    onEnd: () =>
      focusAfterPause(
        [usernameRef.current, resetCodeRef.current, newPasswordRef.current, confirmRef.current],
        submitRef.current,
      ),
  });

  const [isInvalidCredentials, setIsInvalidCredentials] = useState(false);
  const [newResetCode, setNewResetCode] = useState<string | null>(null);

  if (newResetCode !== null) {
    // Unmounting on "Go to sign in", Back or reload drops the code for good (FR-APP-012).
    return <ResetCodeScreen resetCode={newResetCode} />;
  }

  const clientErrors = (forSubmit: boolean): FieldErrors<RecoverField> => {
    const required = forSubmit || form.attempted;
    const errors: FieldErrors<RecoverField> = {};
    if (required && values.username.trim() === '') {
      errors.username = text.usernameRequired;
    }
    if (required && values.resetCode === '') {
      errors.resetCode = text.resetCodeRequired;
    }
    const pair = newPasswordPairProblems(intl, {
      password: values.newPassword,
      confirm: values.confirm,
      showPassword: required || Boolean(form.touched.newPassword),
      showConfirm: required || Boolean(form.touched.confirm),
      required,
    });
    return { ...errors, newPassword: pair.password, confirm: pair.confirm };
  };

  const { shown, count, showSummary } = form.problems(clientErrors(false));

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (form.isSubmitting || pause.isPaused || !api) {
      return;
    }
    form.resetResult();
    setIsInvalidCredentials(false);

    const firstInvalid = form.firstProblem(clientErrors(true));
    if (firstInvalid) {
      form.rejectInvalid(firstInvalid);
      return;
    }

    const submitted = {
      username: values.username,
      resetCode: values.resetCode,
      newPassword: values.newPassword,
    };
    // S1: the reset code and both password fields are cleared after every submit.
    form.beginSend(['resetCode', 'newPassword', 'confirm']);

    try {
      const result = await callApi(() =>
        api.client.POST('/auth/recover/reset-code', { body: submitted }),
      );
      if (result.ok) {
        setNewResetCode(result.data.resetCode);
        return;
      }

      const { error } = result;
      if (error.code === 'database_unavailable') {
        return;
      }
      if (pause.handle(error)) {
        // E8: shared throttle with sign-in, identical for unknown usernames (NFR-SEC-003).
        form.focusSubmitAlert();
        return;
      }
      if (error.code === 'invalid_credentials') {
        // E7: never says whether the username or the code was wrong (NFR-SEC-003).
        setIsInvalidCredentials(true);
        form.failWith(error);
        return;
      }
      if (error.code === 'password_policy') {
        form.showServerErrors(
          {
            errors: { newPassword: text.passwordPolicy },
            body: catalogueRecovery(intl, 'password_policy') ?? undefined,
            details: error.detailsText ?? undefined,
          },
          'alert',
        );
        return;
      }
      if (error.code === 'validation_failed') {
        // An empty value keeps the E1 text; a non-empty value the server refused gets a
        // "Check the ..." text, since "Enter your ..." would be wrong for it.
        const mapped = mapFieldProblems(error, POINTERS, (key, problem) => {
          if (key === 'username') {
            return submitted.username.trim() === '' ? text.usernameRequired : text.usernameCheck;
          }
          if (key === 'resetCode') {
            return submitted.resetCode === '' ? text.resetCodeRequired : text.resetCodeCheck;
          }
          return passwordFieldText(intl, problem);
        });
        const first = mapped && form.firstProblem(mapped);
        if (mapped && first) {
          form.showServerErrors({ errors: mapped, details: error.detailsText ?? undefined }, first);
          return;
        }
        form.failWith(asInterfaceDefect(error));
        return;
      }
      form.failWith(error);
    } finally {
      form.endSend();
    }
  };

  return (
    <AccountLayout title={intl.formatMessage({ id: 'account.recover.title' })}>
      <SubmitErrorAlert
        ref={submitAlertRef}
        id={pauseId}
        error={form.submitError}
        pause={pause}
        isCountedOnButton
        title={isInvalidCredentials ? text.recoverInvalidCredentials : undefined}
        body={isInvalidCredentials ? text.recoverInvalidCredentialsRecovery : undefined}
      />
      {showSummary ? (
        <FormAlert
          ref={formAlertRef}
          count={count}
          body={form.server?.body ?? undefined}
          details={form.server?.details}
        />
      ) : null}
      <form className={accountStyles.form} onSubmit={(event) => void handleSubmit(event)} noValidate>
        <TextField
          ref={usernameRef}
          label={intl.formatMessage({ id: 'account.field.username' })}
          name="username"
          isRequired
          autoComplete="username"
          autoCapitalize="off"
          spellCheck="false"
          value={values.username}
          onChange={(value) => form.setValue('username', value)}
          error={shown.username}
        />
        <PasswordField
          ref={resetCodeRef}
          label={intl.formatMessage({ id: 'account.field.resetCode' })}
          name="resetCode"
          isRequired
          help={text.recoveryLinkHint}
          toggleLabel={intl.formatMessage({ id: 'account.toggle.showResetCode' })}
          autoComplete="off"
          value={values.resetCode}
          onChange={(value) => form.setValue('resetCode', value)}
          error={shown.resetCode}
        />
        <NewPasswordFields
          kind="recovery"
          passwordRef={newPasswordRef}
          confirmRef={confirmRef}
          password={values.newPassword}
          confirm={values.confirm}
          onPasswordChange={(value) => form.setValue('newPassword', value)}
          onConfirmChange={(value) => form.setValue('confirm', value)}
          onPasswordBlur={() => form.touch('newPassword')}
          onConfirmBlur={() => form.touch('confirm')}
          passwordError={shown.newPassword}
          confirmError={shown.confirm}
        />
        <AccountSubmit
          ref={submitRef}
          label={intl.formatMessage({ id: 'account.recover.submit' })}
          pendingLabel={intl.formatMessage({ id: 'account.recover.submitting' })}
          isPending={form.isSubmitting}
          pause={pause}
          pauseId={pauseId}
        />
        <AccountWayOut href="/signin">{intl.formatMessage({ id: 'account.recover.backToSignIn' })}</AccountWayOut>
      </form>
    </AccountLayout>
  );
}
