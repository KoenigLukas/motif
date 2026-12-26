import { useId, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useLinkToken } from '../../session/LinkTokenContext';
import { useSession } from '../../session/SessionContext';
import { FormAlert } from '../../components';
import { catalogueRecovery } from '../../errors';
import accountStyles from './Account.module.css';
import { AccountLayout, AccountSubmit, AccountWayOut, InvalidLinkState, ResetCodeScreen, SubmitErrorAlert, focusAfterPause } from './AccountLayout';
import {
  accountText,
  asInterfaceDefect,
  isUnusableLinkToken,
  newPasswordPairProblems,
  passwordFieldText,
} from './accountRules';
import { NewPasswordFields } from './NewPasswordFields';
import { useAccountForm } from './useAccountForm';
import { useRetryPause } from './useRetryCountdown';
import { mapFieldProblems } from '../shared/useNameDescriptionDialog';

type Field = 'newPassword' | 'confirm';

const FIELD_ORDER: readonly Field[] = ['newPassword', 'confirm'];
const POINTERS = { '/newPassword': 'newPassword' } as const;

/**
 * /recover/link: recovery through an administrator-issued link (CD1:
 * flows/signup-and-recovery.md SR-10, SR-11, E1, E3, E4, E6, E9, E10;
 * wireframes/accounts/recover-link.html). The token is handled as on /signup; the form has
 * no username because the link is bound to the account (FR-AUTH-015).
 */
export function RecoverLinkPage() {
  const { api } = useSession();
  const intl = useIntl();
  const text = accountText(intl);
  const { token, discard } = useLinkToken('/recover/link');
  const [{ field: { newPassword: newPasswordRef, confirm: confirmRef }, submit: submitRef, formAlert: formAlertRef, submitAlert: submitAlertRef }, form] =
    useAccountForm(FIELD_ORDER);
  const { values } = form;
  const pauseId = useId();
  const pause = useRetryPause({
    onEnd: () =>
      focusAfterPause([newPasswordRef.current, confirmRef.current], submitRef.current),
  });

  const [invalidCode, setInvalidCode] = useState<'recovery_link_invalid' | null>(null);
  const [resetCode, setResetCode] = useState<string | null>(null);

  if (resetCode !== null) {
    // Unmounting on "Go to sign in", Back or reload drops the code for good (FR-APP-012).
    return <ResetCodeScreen resetCode={resetCode} />;
  }
  if (invalidCode !== null || isUnusableLinkToken(token)) {
    // E3 and CD1 Q4: missing, short or refused token shows the full-page state, no form.
    return <InvalidLinkState kind="recovery" code={invalidCode ?? undefined} />;
  }

  const clientErrors = (forSubmit: boolean) => {
    const required = forSubmit || form.attempted;
    const pair = newPasswordPairProblems(intl, {
      password: values.newPassword,
      confirm: values.confirm,
      showPassword: required || Boolean(form.touched.newPassword),
      showConfirm: required || Boolean(form.touched.confirm),
      required,
    });
    return { newPassword: pair.password, confirm: pair.confirm };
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
      form.rejectInvalid(firstInvalid);
      return;
    }

    const submittedPassword = values.newPassword;
    // S1: both password fields are cleared on submit; the in-memory token stays.
    form.beginSend(['newPassword', 'confirm']);

    try {
      const result = await callApi(() =>
        api.client.POST('/auth/recover/link', {
          body: { token, newPassword: submittedPassword },
        }),
      );
      if (result.ok) {
        discard();
        setResetCode(result.data.resetCode);
        return;
      }

      const { error } = result;
      if (error.code === 'database_unavailable') {
        return;
      }
      if (error.code === 'recovery_link_invalid') {
        discard();
        setInvalidCode('recovery_link_invalid');
        return;
      }
      if (pause.handle(error)) {
        // CD1 Q2 recommendation A: the shared throttle handler, defensively.
        form.focusSubmitAlert();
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
        if ((error.details.fields ?? []).some((field) => field.field === '/token')) {
          discard();
          setInvalidCode('recovery_link_invalid');
          return;
        }
        const mapped = mapFieldProblems(error, POINTERS, (_key, problem) =>
          passwordFieldText(intl, problem),
        );
        if (mapped) {
          form.showServerErrors({ errors: mapped, details: error.detailsText ?? undefined }, 'newPassword');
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
    <AccountLayout title={intl.formatMessage({ id: 'account.recoverLink.title' })}>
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
          label={intl.formatMessage({ id: 'account.recoverLink.submit' })}
          pendingLabel={intl.formatMessage({ id: 'account.recoverLink.submitting' })}
          isPending={form.isSubmitting}
          pause={pause}
          pauseId={pauseId}
        />
        <AccountWayOut href="/signin">{intl.formatMessage({ id: 'account.recoverLink.goToSignIn' })}</AccountWayOut>
      </form>
    </AccountLayout>
  );
}
