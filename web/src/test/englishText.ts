import type { ErrorCode } from '../api/generated/error-codes';
import { catalogueMessage, catalogueRecovery } from '../errors';
import { createAppIntl, type MessageId } from '../i18n';

/** The English intl, for tests that assert the English wording of the catalogs. */
export const EN = createAppIntl('en');

/** The English message of a catalogue error code. */
export function errMessage(code: ErrorCode): string {
  return catalogueMessage(EN, code);
}

/** The English recovery text of a catalogue error code; fails the test when the code has none. */
export function errRecovery(code: ErrorCode): string {
  const text = catalogueRecovery(EN, code);
  if (text === null) {
    throw new Error(`${code} has no recovery text`);
  }
  return text;
}

/** An English catalog message by id. */
export function en(id: MessageId, values?: Record<string, string | number>): string {
  return EN.formatMessage({ id }, values);
}
