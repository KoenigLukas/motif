import { useMemo } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { ErrorCode } from '../api/generated/error-codes';
import type { MessageId } from '../i18n';
import type { NormalizedApiError } from './catalogue';

/**
 * The intl-aware error text API (D-165). The wording lives in the `errors` catalogs
 * (`errors.<code>.message`, `errors.<code>.recovery`; `not_found` is `errors.notFound.*`); the
 * display class is in `ERROR_DISPLAY_CLASS`. Helpers take the `IntlShape` first (never a hook).
 */

function codeKey(code: ErrorCode): string {
  return code === 'not_found' ? 'notFound' : code;
}

/** The plain-language message of a catalogue error code, in the active language. */
export function catalogueMessage(intl: IntlShape, code: ErrorCode): string {
  return intl.formatMessage({ id: `errors.${codeKey(code)}.message` as MessageId });
}

/** The recovery text of a catalogue error code, or null when the code has none. */
export function catalogueRecovery(intl: IntlShape, code: ErrorCode): string | null {
  const id = `errors.${codeKey(code)}.recovery`;
  if (!(id in intl.messages)) {
    return null;
  }
  return intl.formatMessage({ id: id as MessageId });
}

/** "Code: <code>" for the Details line of a catalogue or unknown error. */
export function errorCodeDetails(intl: IntlShape, code: string): string {
  return intl.formatMessage({ id: 'errors.details.code' }, { code });
}

/** The texts of a normalized API error (any kind), in the active language. */
export interface ErrorTexts {
  readonly message: string;
  readonly recovery: string | null;
  /** The Details line, or null when there is none (an unknown error without a code). */
  readonly detailsText: string | null;
}

const interfaceDefects = new WeakSet<NormalizedApiError>();

/**
 * README C9: `validation_failed` on no field the form owns is an interface defect. The returned copy
 * reads with the text of `invalid_request` in every renderer (`apiErrorTexts`); the real code stays
 * in the Details line.
 */
export function asInterfaceDefect(error: NormalizedApiError): NormalizedApiError {
  const marked = { ...error };
  interfaceDefects.add(marked);
  return marked;
}

/** True for an error returned by `asInterfaceDefect`. */
export function isInterfaceDefect(error: NormalizedApiError): boolean {
  return interfaceDefects.has(error);
}

/** "Can't reach the motif server.": everything that says so is one message on screen (D-277). */
export const networkErrorTitle = (intl: IntlShape): string => intl.formatMessage({ id: 'errors.networkError.message' });

/** The texts of the error in the active language (the `invalid_request` ones for a marked error). */
export function apiErrorTexts(intl: IntlShape, error: NormalizedApiError): ErrorTexts {
  if (error.kind === 'catalogue' && interfaceDefects.has(error)) {
    return {
      message: catalogueMessage(intl, 'invalid_request'),
      recovery: catalogueRecovery(intl, 'invalid_request'),
      detailsText: errorCodeDetails(intl, error.code),
    };
  }
  if (error.kind === 'catalogue') {
    return {
      message: catalogueMessage(intl, error.code),
      recovery: catalogueRecovery(intl, error.code),
      detailsText: errorCodeDetails(intl, error.code),
    };
  }
  if (error.kind === 'network') {
    return {
      message: networkErrorTitle(intl),
      recovery: intl.formatMessage({ id: 'errors.networkError.recovery' }),
      detailsText: intl.formatMessage({ id: 'errors.networkError.details' }),
    };
  }
  const server = error.status >= 500;
  return {
    message: intl.formatMessage({
      id: server ? 'errors.unknownServerError.message' : 'errors.unknownClientError.message',
    }),
    recovery: intl.formatMessage({
      id: server ? 'errors.unknownServerError.recovery' : 'errors.unknownClientError.recovery',
    }),
    detailsText: error.code === null ? null : errorCodeDetails(intl, error.code),
  };
}

/** The error text helpers bound to the active language, for components. */
export interface ErrorTextApi {
  readonly message: (code: ErrorCode) => string;
  readonly recovery: (code: ErrorCode) => string | null;
  readonly texts: (error: NormalizedApiError) => ErrorTexts;
}

export function useErrorText(): ErrorTextApi {
  const intl = useIntl();
  return useMemo(
    () => ({
      message: (code) => catalogueMessage(intl, code),
      recovery: (code) => catalogueRecovery(intl, code),
      texts: (error) => apiErrorTexts(intl, error),
    }),
    [intl],
  );
}
