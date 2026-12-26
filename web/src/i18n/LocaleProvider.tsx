import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { I18nProvider } from 'react-aria-components';
import { IntlProvider } from 'react-intl';
import type { Locale } from './catalogTypes';
import { intlConfig } from './intl';

/** The per-browser language setting (D-165): `en` or `de`; absent means "follow the browser". */
export const LANGUAGE_STORAGE_KEY = 'motif.language';

function isLocale(value: unknown): value is Locale {
  return value === 'en' || value === 'de';
}

/** The stored language setting, or null when none is stored or storage is unavailable. */
export function readStoredLocale(): Locale | null {
  try {
    const value = window.localStorage.getItem(LANGUAGE_STORAGE_KEY);
    return isLocale(value) ? value : null;
  } catch {
    return null;
  }
}

function writeStoredLocale(locale: Locale): void {
  try {
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, locale);
  } catch {
    // Storage blocked or full: the choice still applies until the page is reloaded.
  }
}

/** The browser's first preferred language: `de*` gives German, anything else English. */
export function browserLocale(nav: Pick<Navigator, 'language' | 'languages'> = navigator): Locale {
  const preferred = nav.languages?.[0] ?? nav.language ?? '';
  return preferred.toLowerCase().startsWith('de') ? 'de' : 'en';
}

/** The locale the interface starts in: the stored setting, else the browser language. */
export function detectLocale(): Locale {
  return readStoredLocale() ?? browserLocale();
}

export interface LocaleSetting {
  readonly locale: Locale;
  /** Switches the interface language and stores it for this browser. */
  readonly setLocale: (locale: Locale) => void;
}

const LocaleSettingContext = createContext<LocaleSetting | null>(null);

export interface LocaleProviderProps {
  readonly children: ReactNode;
  /** Starts in this locale instead of the detected one (tests). */
  readonly initialLocale?: Locale;
  /**
   * Keeps `<html lang>` in step (default). The tests' default English wrapper turns it off, so a
   * nearer provider of a test owns the attribute: an outer layout effect would run last and win.
   */
  readonly syncDocumentLang?: boolean;
}

/**
 * Sets react-intl and React Aria to the same locale and keeps `<html lang>` in step (ADR 0056).
 * Mounted once at the root, above the router and every other provider.
 */
export function LocaleProvider({
  children,
  initialLocale,
  syncDocumentLang = true,
}: LocaleProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(() => initialLocale ?? detectLocale());

  const setLocale = useCallback((next: Locale) => {
    writeStoredLocale(next);
    setLocaleState(next);
  }, []);

  useLayoutEffect(() => {
    if (syncDocumentLang) {
      document.documentElement.lang = locale;
    }
  }, [locale, syncDocumentLang]);

  const setting = useMemo<LocaleSetting>(() => ({ locale, setLocale }), [locale, setLocale]);
  const config = useMemo(() => intlConfig(locale), [locale]);

  return (
    <LocaleSettingContext.Provider value={setting}>
      <IntlProvider {...config}>
        <I18nProvider locale={locale}>{children}</I18nProvider>
      </IntlProvider>
    </LocaleSettingContext.Provider>
  );
}

/** The current interface language and its setter, for the Profile language setting. */
export function useLocaleSetting(): LocaleSetting {
  const setting = useContext(LocaleSettingContext);
  if (!setting) {
    throw new Error('useLocaleSetting must be used inside LocaleProvider');
  }
  return setting;
}
