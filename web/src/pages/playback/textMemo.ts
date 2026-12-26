import type { IntlShape } from 'react-intl';

/**
 * Builds a record of texts once per `IntlShape`, so a component can read `texts(intl).X` in render
 * and in callbacks without a changing dependency (the shape only changes with the language).
 */
export function memoByIntl<T extends object>(build: (intl: IntlShape) => T): (intl: IntlShape) => T {
  const cache = new WeakMap<IntlShape, T>();
  return (intl) => {
    let value = cache.get(intl);
    if (!value) {
      value = build(intl);
      cache.set(intl, value);
    }
    return value;
  };
}
