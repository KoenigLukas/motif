import { createIntl, createIntlCache, type IntlConfig, type IntlShape } from 'react-intl';
import type { Locale } from './catalogTypes';
import { de } from './catalogs/de';
import { en, type MessageId } from './catalogs/en';
import './messageIds';

export const CATALOGS: Readonly<Record<Locale, Readonly<Record<MessageId, string>>>> = { en, de };

/**
 * A missing message or a broken ICU pattern fails a test loudly (the error is thrown out of the
 * render); in the browser it is only logged and react-intl shows the message ID.
 */
export function handleIntlError(error: Parameters<NonNullable<IntlConfig['onError']>>[0]): void {
  if (import.meta.env.MODE === 'test') {
    throw error;
  }
  console.error(error);
}

/** The react-intl configuration of one locale, shared by LocaleProvider and createAppIntl. */
export function intlConfig(locale: Locale): IntlConfig {
  return {
    locale,
    defaultLocale: 'en',
    messages: CATALOGS[locale],
    onError: handleIntlError,
  };
}

const cache = createIntlCache();

/**
 * An `IntlShape` outside React, for tests of non-component helpers. Components use `useIntl()` and
 * pass the result to helpers that take `intl: IntlShape`.
 */
export function createAppIntl(locale: Locale): IntlShape {
  return createIntl(intlConfig(locale), cache);
}
