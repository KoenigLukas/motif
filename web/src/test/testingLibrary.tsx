/**
 * Testing Library with the English LocaleProvider around every render (ADR 0056). vitest.config.ts
 * resolves every `@testing-library/react` import to this module, so tests keep importing the real
 * package name; only this file reaches the real one.
 */
import * as rtl from '@testing-library/react';
import type { JSXElementConstructor, ReactNode } from 'react';
import { LocaleProvider, type Locale } from '../i18n';

export * from '@testing-library/react';

type Wrapper = JSXElementConstructor<{ children: ReactNode }>;

/** A wrapper that renders its children in `locale`; pass it as `wrapper` to test German text. */
export function localeWrapper(locale: Locale): Wrapper {
  return wrapInLocale(locale, undefined, true);
}

function wrapInLocale(locale: Locale, inner: Wrapper | undefined, syncDocumentLang: boolean): Wrapper {
  const Inner = inner;
  return function LocaleTestWrapper({ children }: { children: ReactNode }) {
    return (
      <LocaleProvider initialLocale={locale} syncDocumentLang={syncDocumentLang}>
        {Inner ? <Inner>{children}</Inner> : children}
      </LocaleProvider>
    );
  };
}

// A caller's own wrapper renders inside the English provider; a caller's LocaleProvider (for
// example localeWrapper('de'), or the one MotifApp's App mounts) is the nearer one and wins. The
// default provider leaves `<html lang>` to such a nearer provider.
function defaultWrapper(callerWrapper: unknown): Wrapper {
  return wrapInLocale('en', callerWrapper as Wrapper | undefined, false);
}

export const render = ((ui: Parameters<typeof rtl.render>[0], options?: rtl.RenderOptions) =>
  rtl.render(ui, { ...options, wrapper: defaultWrapper(options?.wrapper) })) as typeof rtl.render;

export const renderHook = ((
  callback: (props: unknown) => unknown,
  options?: rtl.RenderHookOptions<unknown>,
) =>
  rtl.renderHook(callback, {
    ...options,
    wrapper: defaultWrapper(options?.wrapper),
  })) as typeof rtl.renderHook;
