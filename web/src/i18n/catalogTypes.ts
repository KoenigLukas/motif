/** The interface languages (D-165). English is the source catalog. */
export type Locale = 'en' | 'de';

export const SUPPORTED_LOCALES: readonly Locale[] = ['en', 'de'];

/**
 * The English messages of one area: every key starts with the area name (`rooms.detail.deleteTitle`),
 * so two areas can never define the same key.
 */
export type AreaMessages<Area extends string> = Readonly<Record<`${Area}.${string}`, string>>;

/**
 * The German messages of one area: one string per English key. Write them with `translation()`, which
 * also rejects extra keys (ADR 0056).
 */
export type TranslationOf<T> = { readonly [K in keyof T]: string };

/**
 * Writes the German messages of an area (or of the merged index) with exactly the keys of the English
 * source `E`: a missing key, an extra key (also when `E` is empty) and a key that arrives through a
 * spread are all type errors. Usage: `translation<typeof en>()({ ... })`.
 */
export function translation<E>(): <const D extends TranslationOf<E>>(
  messages: D & Record<Exclude<keyof D, keyof E>, never>,
) => D {
  return (messages) => messages;
}
