import { useId, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useLinkToken } from '../../session/LinkTokenContext';
import { useSession } from '../../session/SessionContext';
import { FormAlert, TextField } from '../../components';
import { catalogueMessage, catalogueRecovery } from '../../errors';
import accountStyles from './Account.module.css';
import { AccountLayout, AccountSubmit, AccountWayOut, InvalidLinkState, ResetCodeScreen, SubmitErrorAlert, focusAfterPause } from './AccountLayout';
import {
  accountText,
  asInterfaceDefect,
  isUnusableLinkToken,
  newPasswordPairProblems,
  passwordFieldText,
  usernameFormatProblem,
} from './accountRules';
import { NewPasswordFields } from './NewPasswordFields';
import { useAccountForm, type FieldErrors } from './useAccountForm';
import { useRetryPause } from './useRetryCountdown';
import { mapFieldProblems } from '../shared/useNameDescriptionDialog';

type SignupField = 'username' | 'password' | 'confirm';

const FIELD_ORDER: readonly SignupField[] = ['username', 'password', 'confirm'];
const POINTERS = { '/username': 'username', '/password': 'password' } as const;

/**
 * /signup (CD1: flows/signup-and-recovery.md SR-1 to SR-6, E1 to E6, E9, E10;
 * wireframes/accounts/signup.html). The invitation token was read from `#token=` and
 * stripped from the address by LinkTokenProvider; it stays in memory only. Signup creates
 * no session: success shows the one-time reset code, then "Go to sign in".
 */
export function SignupPage() {
  const { api } = useSession();
  const intl = useIntl();
  const text = accountText(intl);
  const { token, discard } = useLinkToken('/signup');
  const [{ field: { username: usernameRef, password: passwordRef, confirm: confirmRef }, submit: submitRef, formAlert: formAlertRef, submitAlert: submitAlertRef }, form] =
    useAccountForm(FIELD_ORDER);
  const { values } = form;
  const pauseId = useId();
  const pause = useRetryPause({
    onEnd: () =>
      focusAfterPause(
        [usernameRef.current, passwordRef.current, confirmRef.current],
        submitRef.current,
      ),
  });

  const [invalidCode, setInvalidCode] = useState<'invitation_invalid' | null>(null);
  const [resetCode, setResetCode] = useState<string | null>(null);

  if (resetCode !== null) {
    // Unmounting on "Go to sign in", Back or reload drops the code for good (FR-APP-012).
    return <ResetCodeScreen resetCode={resetCode} />;
  }
  if (invalidCode !== null || isUnusableLinkToken(token)) {
    // E2 and CD1 Q4: missing, short or refused token shows the full-page state, no form.
    return <InvalidLinkState kind="invitation" code={invalidCode ?? undefined} />;
  }

  const clientErrors = (forSubmit: boolean): FieldErrors<SignupField> => {
    const required = forSubmit || form.attempted;
    const show = (field: SignupField) => required || form.touched[field];
    const pair = newPasswordPairProblems(intl, {
      password: values.password,
      confirm: values.confirm,
      showPassword: Boolean(show('password')),
      showConfirm: Boolean(show('confirm')),
      required,
    });
    const errors: FieldErrors<SignupField> = {};
    if (show('username')) {
      errors.username = usernameFormatProblem(intl, values.username);
    }
    return { ...errors, ...pair };
  };

  const { shown, count, showSummary } = form.problems(clientErrors(false));

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (form.isSubmitting || pause.isPaused || !api || token === null) {
      return;
    }
    form.resetResult();

    const firstInvalid = form.firstProblem(clientErrors(true));
    if (firstInvalid) {
      // E1: nothing is sent; focus moves to the first invalid field (A15).
      form.rejectInvalid(firstInvalid);
      return;
    }

    const { username, password } = values;
    // S1: both password fields are cleared on submit; username and token stay.
    form.beginSend(['password', 'confirm'], ['password', 'confirm']);

    try {
      const result = await callApi(() =>
        api.client.POST('/auth/signup', {
          body: { token, username, password },
        }),
      );
      if (result.ok) {
        discard();
        setResetCode(result.data.resetCode);
        return;
      }

      const { error } = result;
      if (error.code === 'database_unavailable') {
        // E9: the session context shows "Server not ready"; the token stays in memory.
        return;
      }
      if (error.code === 'invitation_invalid') {
        discard();
        setInvalidCode('invitation_invalid');
        return;
      }
      if (pause.handle(error)) {
        form.focusSubmitAlert();
        return;
      }
      if (error.code === 'username_taken') {
        // E5: username kept for editing, token kept so the retry can succeed (FR-AUTH-011).
        form.showServerErrors(
          {
            errors: { username: catalogueMessage(intl, 'username_taken') },
            body: catalogueRecovery(intl, 'username_taken') ?? undefined,
            details: error.detailsText ?? undefined,
          },
          'username',
        );
        return;
      }
      if (error.code === 'password_policy') {
        form.showServerErrors(
          {
            errors: { password: text.passwordPolicy },
            body: catalogueRecovery(intl, 'password_policy') ?? undefined,
            details: error.detailsText ?? undefined,
          },
          'alert',
        );
        return;
      }
      if (error.code === 'validation_failed') {
        if ((error.details.fields ?? []).some((field) => field.field === '/token')) {
          // E6 and CD1 Q4: a truncated link is treated as an unusable invitation.
          discard();
          setInvalidCode('invitation_invalid');
          return;
        }
        const mapped = mapFieldProblems(error, POINTERS, (key, problem) =>
          key === 'username' ? text.usernameFormat : passwordFieldText(intl, problem),
        );
        const first = mapped && form.firstProblem(mapped);
        if (mapped && first) {
          form.showServerErrors({ errors: mapped, details: error.detailsText ?? undefined }, first);
          return;
        }
        // C9: a validation problem on no field this form owns is an interface defect.
        form.failWith(asInterfaceDefect(error));
        return;
      }
      // E10 and C3 to C9: inline alert, username and token kept.
      form.failWith(error);
    } finally {
      form.endSend();
    }
  };

  return (
    <AccountLayout title={intl.formatMessage({ id: 'account.signUp.title' })}>
      <SubmitErrorAlert ref={submitAlertRef} id={pauseId} error={form.submitError} pause={pause} isCountedOnButton />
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
          help={shown.username === text.usernameFormat ? undefined : text.usernameHelp}
          autoComplete="username"
          autoCapitalize="off"
          spellCheck="false"
          value={values.username}
          onChange={(value) => form.setValue('username', value)}
          onBlur={() => form.touch('username')}
          error={shown.username}
        />
        <NewPasswordFields
          kind="signup"
          passwordRef={passwordRef}
          confirmRef={confirmRef}
          password={values.password}
          confirm={values.confirm}
          onPasswordChange={(value) => form.setValue('password', value)}
          onConfirmChange={(value) => form.setValue('confirm', value)}
          onPasswordBlur={() => form.touch('password')}
          onConfirmBlur={() => form.touch('confirm')}
          passwordError={shown.password}
          confirmError={shown.confirm}
        />
        <AccountSubmit
          ref={submitRef}
          label={intl.formatMessage({ id: 'account.signUp.submit' })}
          pendingLabel={intl.formatMessage({ id: 'account.signUp.submitting' })}
          isPending={form.isSubmitting}
          pause={pause}
          pauseId={pauseId}
        />
        <AccountWayOut href="/signin">{intl.formatMessage({ id: 'account.signUp.goToSignIn' })}</AccountWayOut>
      </form>
    </AccountLayout>
  );
}
