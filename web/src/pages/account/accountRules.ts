import type { IntlShape } from 'react-intl';
import { codePointLength } from '../../api';
import type { NormalizedApiError } from '../../errors';
import type { MessageId } from '../../i18n';

/*
 * Field rules and texts of the account entry pages (CD1: flows/signup-and-recovery.md E1,
 * flows/sign-in.md E1 to E4). The limits mirror contracts/openapi/app-api.yaml:
 * Username `^[A-Za-z0-9._-]{3,32}$`, NewPassword minLength 8, maxLength 256, pattern `^[^ ]*$`,
 * LinkToken minLength 32, maxLength 128. Server error texts come from the error catalogue
 * (English until CV.16); the per-operation texts below are the overrides of accessibility.md
 * 5.3 that the flows name (M4), or client-only checks that have no error code. Every text comes
 * from the `account` catalog through the `IntlShape` the caller passes first.
 */

export const USERNAME_PATTERN = /^[A-Za-z0-9._-]{3,32}$/;
export const PASSWORD_MIN_LENGTH = 8;
export const PASSWORD_MAX_LENGTH = 256;
export const LINK_TOKEN_MIN_LENGTH = 32;
export const LINK_TOKEN_MAX_LENGTH = 128;

export interface PasswordRule {
  id: string;
  /** Rule text, for example "At least 8 characters". The page supplies it from the contract policy. */
  label: string;
  /** Returns true when the rule is met by the current value. */
  test: (value: string) => boolean;
}

/** The texts the account forms share, in the language of `intl`. */
export function accountText(intl: IntlShape) {
  const t = (id: MessageId) => intl.formatMessage({ id });
  return {
    usernameHelp: t('account.rules.usernameHelp'),
    usernameFormat: t('account.rules.usernameFormat'),
    usernameRequired: t('account.rules.usernameRequired'),
    passwordRequired: t('account.rules.passwordRequired'),
    newPasswordRequired: t('account.rules.newPasswordRequired'),
    confirmRequired: t('account.rules.confirmRequired'),
    resetCodeRequired: t('account.rules.resetCodeRequired'),
    /** Server-side refusal of a non-empty value the form cannot check itself (README C9 mapped to the field). */
    usernameCheck: t('account.rules.usernameCheck'),
    passwordCheck: t('account.rules.passwordCheck'),
    resetCodeCheck: t('account.rules.resetCodeCheck'),
    passwordPolicy: t('account.rules.passwordPolicy'),
    passwordTooLong: t('account.rules.passwordTooLong'),
    mismatch: t('account.rules.mismatch'),
    firstAdminHint: t('account.signIn.firstAdminHint'),
    recoveryLinkHint: t('account.recover.linkHint'),
    sessionEnded: t('account.notice.sessionEnded'),
    resetCodeWarning: t('account.resetCode.warning'),
    /** Override of 5.3 for recoverWithResetCode (signup-and-recovery.md E7, NFR-SEC-003). */
    recoverInvalidCredentials: t('account.notice.recoverInvalidCredentials'),
    recoverInvalidCredentialsRecovery: t('account.notice.recoverInvalidCredentialsRecovery'),
    /** One polite announcement when a throttle pause has run out (A14). */
    retryAvailable: t('account.notice.retryAvailable'),
    resetCodeAcknowledge: t('account.resetCode.acknowledge'),
    invitationUnavailable: t('account.invalidLink.invitationTitle'),
    recoveryLinkUnavailable: t('account.invalidLink.recoveryTitle'),
  };
}

/** The password policy rules shown before submission (FR-APP-010, FR-AUTH-010). */
export function passwordRules(intl: IntlShape): readonly PasswordRule[] {
  return [
    {
      id: 'length',
      label: intl.formatMessage({ id: 'account.rules.ruleLength' }),
      test: (value) => codePointLength(value) >= PASSWORD_MIN_LENGTH,
    },
    {
      id: 'no-spaces',
      label: intl.formatMessage({ id: 'account.rules.ruleNoSpaces' }),
      test: (value) => !value.includes(' '),
    },
  ];
}

/** Client-side check of a new password; undefined when it meets the contract's policy. */
export function newPasswordProblem(
  intl: IntlShape,
  value: string,
  required = true,
): string | undefined {
  const text = accountText(intl);
  if (value === '') {
    return required ? text.newPasswordRequired : undefined;
  }
  const length = codePointLength(value);
  if (length > PASSWORD_MAX_LENGTH) {
    return text.passwordTooLong;
  }
  if (length < PASSWORD_MIN_LENGTH || value.includes(' ')) {
    return text.passwordPolicy;
  }
  return undefined;
}

/** Client-side check of a signup username; undefined when it matches the contract pattern. */
export function usernameFormatProblem(intl: IntlShape, value: string): string | undefined {
  const text = accountText(intl);
  if (value === '') {
    return text.usernameRequired;
  }
  return USERNAME_PATTERN.test(value) ? undefined : text.usernameFormat;
}

/** True when the link token cannot be valid (missing, empty or outside the LinkToken bounds). */
export function isUnusableLinkToken(token: string | null): boolean {
  return (
    token === null ||
    codePointLength(token) < LINK_TOKEN_MIN_LENGTH ||
    codePointLength(token) > LINK_TOKEN_MAX_LENGTH
  );
}

/** Field pointers from `details.fields` (JSON pointers such as `/username`). */
export function fieldPointers(error: NormalizedApiError): readonly string[] {
  return (error.details.fields ?? []).map((field) => field.field);
}

// README C9 (an interface defect reads as `invalid_request` everywhere): see `asInterfaceDefect`.
export { asInterfaceDefect } from '../../errors';

/** Text for a server-reported field problem of a password member. */
export function passwordFieldText(intl: IntlShape, problem: string | undefined): string {
  const text = accountText(intl);
  return problem === 'too_long' ? text.passwordTooLong : text.passwordPolicy;
}

/** Wait in seconds for `throttled` and `rate_limited`, from details.retryAfterSeconds or Retry-After. */
export function retryWaitSeconds(error: NormalizedApiError): number | null {
  if (error.code !== 'throttled' && error.code !== 'rate_limited') {
    return null;
  }
  const seconds = error.details.retryAfterSeconds;
  return seconds !== undefined && seconds > 0 ? seconds : null;
}

/** The ticking part of a throttle pause, shown outside any live region (A14). */
export function remainingText(intl: IntlShape, seconds: number): string {
  return intl.formatMessage({ id: 'account.notice.pauseRemaining' }, { seconds });
}

/**
 * The alert text of a pause, with the wait the server named; it does not tick: override of 5.3 for `throttled` (sign-in.md E3, signup-and-recovery.md E8)
 * and `rate_limited` (flows/README.md C5).
 */
export function waitMessage(
  intl: IntlShape,
  code: 'throttled' | 'rate_limited',
  seconds: number,
): string {
  return intl.formatMessage(
    { id: code === 'throttled' ? 'account.notice.pauseThrottled' : 'account.notice.pauseRateLimited' },
    { seconds },
  );
}

/**
 * The client-side problems of a new-password pair, shared by signup and both recovery forms:
 * `showPassword` and `showConfirm` say whether the fields were touched or the form attempted;
 * the confirmation also shows a mismatch once it is as long as the password; `required` adds
 * the "enter ..." texts for empty values.
 */
export function newPasswordPairProblems(
  intl: IntlShape,
  v: {
    readonly password: string;
    readonly confirm: string;
    readonly showPassword: boolean;
    readonly showConfirm: boolean;
    readonly required: boolean;
  },
): { password?: string; confirm?: string } {
  const text = accountText(intl);
  const errors: { password?: string; confirm?: string } = {};
  if (v.showPassword) {
    errors.password = newPasswordProblem(intl, v.password, v.required);
  }
  if (v.confirm !== '' && v.confirm !== v.password && (v.showConfirm || v.confirm.length >= v.password.length)) {
    errors.confirm = text.mismatch;
  } else if (v.confirm === '' && v.required) {
    errors.confirm = text.confirmRequired;
  }
  return errors;
}
