import { useId, useRef, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { useSession } from '../../session/SessionContext';
import { Alert, FormAlert, PasswordField, TextField } from '../../components';
import type { NormalizedApiError } from '../../errors';
import accountStyles from './Account.module.css';
import { AccountLayout, AccountSubmit, AccountWayOut, SubmitErrorAlert, focusAfterPause } from './AccountLayout';
import { accountText, asInterfaceDefect, fieldPointers } from './accountRules';
import { useRetryPause } from './useRetryCountdown';
import { useFocusRequest } from '../../hooks/useFocusRequest';

interface SignInErrors {
  readonly username?: string;
  readonly password?: string;
}

function countErrors(errors: SignInErrors): number {
  return Object.values(errors).filter(Boolean).length;
}

/**
 * /signin (CD1: flows/sign-in.md SI-3 to SI-6, E1 to E6; wireframes/accounts/signin.html).
 * On success the session context navigates to the sanitized ?next= path, or /speakers,
 * with a history replace (ia.md section 7). No "Create account" link (FR-AUTH-011).
 */
export function SignInPage() {
  const { signIn, signInNotice, signOut, isSigningOut } = useSession();
  const intl = useIntl();
  const text = accountText(intl);
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const submitRef = useRef<HTMLButtonElement>(null);
  const formAlertRef = useRef<HTMLDivElement>(null);
  const submitAlertRef = useRef<HTMLDivElement>(null);
  const pauseId = useId();

  const pause = useRetryPause({
    onEnd: () => focusAfterPause([usernameRef.current, passwordRef.current], submitRef.current),
  });
  const requestFocus = useFocusRequest();

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<SignInErrors>({});
  const [submitError, setSubmitError] = useState<NormalizedApiError | null>(null);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (isSubmitting || pause.isPaused) {
      return;
    }

    const submittedPassword = password;
    // S1: the password is cleared on every submit, successful or not.
    setPassword('');
    setSubmitError(null);
    pause.clear();

    // E1: empty fields are reported before anything is sent.
    const clientErrors: SignInErrors = {
      username: username.trim() === '' ? text.usernameRequired : undefined,
      password: submittedPassword === '' ? text.passwordRequired : undefined,
    };
    setFieldErrors(clientErrors);
    if (countErrors(clientErrors) > 0) {
      requestFocus(() => (clientErrors.username ? usernameRef : passwordRef).current);
      return;
    }

    setIsSubmitting(true);
    try {
      const result = await signIn(username, submittedPassword);
      if (result.ok) {
        return;
      }
      const { error } = result;
      if (error.code === 'database_unavailable') {
        // The session context switches to "Server not ready" (E6).
        return;
      }
      if (pause.handle(error)) {
        // E3, E4: submit disabled with a live countdown, username kept.
        requestFocus(() => submitAlertRef.current);
        return;
      }
      if (error.code === 'validation_failed') {
        // E1: the per-field texts of the client check; a non-empty value the server still
        // refused gets a "Check the ..." text instead of "Enter your ...".
        const pointers = fieldPointers(error);
        const mapped: SignInErrors = {
          username: pointers.includes('/username')
            ? username.trim() === ''
              ? text.usernameRequired
              : text.usernameCheck
            : undefined,
          password: pointers.includes('/password')
            ? submittedPassword === ''
              ? text.passwordRequired
              : text.passwordCheck
            : undefined,
        };
        if (countErrors(mapped) > 0) {
          setFieldErrors(mapped);
          requestFocus(() => formAlertRef.current);
          return;
        }
        // C9: a validation problem on no field this form owns is an interface defect.
        setSubmitError(asInterfaceDefect(error));
        requestFocus(() => submitAlertRef.current);
        return;
      }
      setSubmitError(error);
      // E2: keep the username, focus the cleared password (FR-APP-005); other refusals focus the alert.
      requestFocus(() =>
        error.code === 'invalid_credentials' ? passwordRef.current : submitAlertRef.current,
      );
    } finally {
      setIsSubmitting(false);
    }
  };

  // Only a new installation has no account yet, and that shows as a refused sign-in.
  const hint = submitError?.code === 'invalid_credentials' ? <p className={accountStyles.hint}>{text.firstAdminHint}</p> : undefined;

  return (
    <AccountLayout title={intl.formatMessage({ id: 'account.signIn.title' })} after={hint}>
      {signInNotice?.kind === 'session_ended' ? (
        <Alert variant="info" title={text.sessionEnded} />
      ) : null}
      {signInNotice?.kind === 'unconfirmed_signout' ? (
        <Alert
          variant="warning"
          title={
            signInNotice.networkFailure
              ? intl.formatMessage({ id: 'errors.offlineSignOut.title' })
              : intl.formatMessage({ id: 'errors.offlineSignOut.unconfirmedTitle' })
          }
          body={
            signInNotice.networkFailure
              ? intl.formatMessage({ id: 'errors.offlineSignOut.body' })
              : intl.formatMessage({ id: 'errors.offlineSignOut.unconfirmedBody' })
          }
          action={{
            label: intl.formatMessage({ id: 'errors.offlineSignOut.recovery' }),
            onPress: () => {
              if (!isSigningOut) {
                void signOut();
              }
            },
          }}
        />
      ) : null}
      <SubmitErrorAlert ref={submitAlertRef} id={pauseId} error={submitError} pause={pause} isCountedOnButton />
      <FormAlert ref={formAlertRef} count={countErrors(fieldErrors)} />
      <form className={accountStyles.form} onSubmit={(event) => void handleSubmit(event)} noValidate>
        <TextField
          ref={usernameRef}
          label={intl.formatMessage({ id: 'account.field.username' })}
          name="username"
          isRequired
          autoComplete="username"
          autoCapitalize="off"
          spellCheck="false"
          value={username}
          onChange={(value) => {
            setUsername(value);
            setFieldErrors((previous) =>
              previous.username ? { ...previous, username: undefined } : previous,
            );
          }}
          error={fieldErrors.username}
        />
        <PasswordField
          ref={passwordRef}
          label={intl.formatMessage({ id: 'account.field.password' })}
          name="password"
          isRequired
          autoComplete="current-password"
          value={password}
          onChange={(value) => {
            setPassword(value);
            setFieldErrors((previous) =>
              previous.password ? { ...previous, password: undefined } : previous,
            );
          }}
          error={fieldErrors.password}
        />
        <AccountSubmit
          ref={submitRef}
          label={intl.formatMessage({ id: 'account.signIn.submit' })}
          pendingLabel={intl.formatMessage({ id: 'account.signIn.submitting' })}
          isPending={isSubmitting}
          pause={pause}
          pauseId={pauseId}
        />
        <AccountWayOut href="/recover">{intl.formatMessage({ id: 'account.signIn.forgot' })}</AccountWayOut>
      </form>
    </AccountLayout>
  );
}
