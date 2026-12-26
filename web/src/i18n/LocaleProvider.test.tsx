import { act, cleanup, render, renderHook, screen } from '@testing-library/react';
import { useLocale } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { localeWrapper } from '../test/testingLibrary';
import {
  LANGUAGE_STORAGE_KEY,
  LocaleProvider,
  browserLocale,
  detectLocale,
  useLocaleSetting,
} from './LocaleProvider';

function Probe() {
  const intl = useIntl();
  const { locale: racLocale } = useLocale();
  const { locale } = useLocaleSetting();
  return (
    <p>
      <span data-testid="setting">{locale}</span>
      <span data-testid="intl">{intl.locale}</span>
      <span data-testid="rac">{racLocale}</span>
      <span data-testid="text">{intl.formatMessage({ id: 'errors.unknownRoute.heading' })}</span>
    </p>
  );
}

function stubNavigator(languages: readonly string[], language = languages[0] ?? '') {
  vi.spyOn(window.navigator, 'languages', 'get').mockReturnValue(languages);
  vi.spyOn(window.navigator, 'language', 'get').mockReturnValue(language);
}

describe('LocaleProvider', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  // Verifies: NFR-APP-001
  it('maps the browser language: de* gives German, anything else English', () => {
    expect(browserLocale({ languages: ['de-AT', 'en'], language: 'de-AT' })).toBe('de');
    expect(browserLocale({ languages: ['DE'], language: 'DE' })).toBe('de');
    expect(browserLocale({ languages: ['en-US', 'de'], language: 'en-US' })).toBe('en');
    expect(browserLocale({ languages: ['fr-FR'], language: 'fr-FR' })).toBe('en');
    expect(browserLocale({ languages: [], language: 'de-CH' })).toBe('de');
    expect(browserLocale({ languages: [], language: '' })).toBe('en');
  });

  // Verifies: NFR-APP-001
  it('prefers the stored setting over the browser language and ignores unknown values', () => {
    stubNavigator(['de-DE']);
    expect(detectLocale()).toBe('de');
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, 'en');
    expect(detectLocale()).toBe('en');
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, 'cs');
    expect(detectLocale()).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('falls back to the browser language when storage throws', () => {
    stubNavigator(['de']);
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('SecurityError');
    });
    expect(detectLocale()).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('sets react-intl, React Aria and <html lang> to the detected locale', () => {
    stubNavigator(['de-DE']);
    // The nearer provider wins over the English test default.
    render(
      <LocaleProvider>
        <Probe />
      </LocaleProvider>,
    );
    expect(screen.getByTestId('setting')).toHaveTextContent('de');
    expect(screen.getByTestId('intl')).toHaveTextContent('de');
    expect(screen.getByTestId('rac')).toHaveTextContent('de');
    expect(screen.getByTestId('text')).toHaveTextContent('Seite nicht gefunden');
    expect(document.documentElement.lang).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('renders English by default in tests', () => {
    stubNavigator(['de-DE']);
    render(<Probe />);
    expect(screen.getByTestId('rac')).toHaveTextContent('en');
    expect(screen.getByTestId('text')).toHaveTextContent('Page not found');
  });

  // Verifies: NFR-APP-001
  it('renders German through localeWrapper("de")', () => {
    render(<Probe />, { wrapper: localeWrapper('de') });
    expect(screen.getByTestId('text')).toHaveTextContent('Seite nicht gefunden');
    expect(document.documentElement.lang).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('switches and stores the language through useLocaleSetting', () => {
    const { result } = renderHook(() => ({ setting: useLocaleSetting(), intl: useIntl() }), {
      wrapper: localeWrapper('en'),
    });
    expect(document.documentElement.lang).toBe('en');
    expect(result.current.setting.locale).toBe('en');

    act(() => {
      result.current.setting.setLocale('de');
    });

    expect(result.current.setting.locale).toBe('de');
    expect(result.current.intl.locale).toBe('de');
    expect(window.localStorage.getItem(LANGUAGE_STORAGE_KEY)).toBe('de');
    expect(document.documentElement.lang).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('still switches when storage throws on write', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('QuotaExceededError');
    });
    const { result } = renderHook(() => useLocaleSetting());
    act(() => {
      result.current.setLocale('de');
    });
    expect(result.current.locale).toBe('de');
  });

  // Verifies: NFR-APP-001
  it('fails a test loudly on a missing message', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    function Missing() {
      const intl = useIntl();
      // @ts-expect-error -- an unknown message ID is a type error (typed IDs, ADR 0056)
      return <p>{intl.formatMessage({ id: 'errors.doesNotExist' })}</p>;
    }
    expect(() => render(<Missing />)).toThrow(/errors\.doesNotExist/);
  });
});
