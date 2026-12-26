import type { IntlShape } from 'react-intl';

/** Date text shared by the profile and administration pages, in the active language (D-165). */
export function formatIsoDate(intl: IntlShape, iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? iso : intl.formatDate(date, { dateStyle: 'medium' });
}

export function formatIsoDateTime(intl: IntlShape, iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime())
    ? iso
    : intl.formatDate(date, { dateStyle: 'medium', timeStyle: 'short' });
}

/** "Grill, Loft and Deck": names joined as a list in the active language. */
export function joinNames(intl: IntlShape, names: readonly string[]): string {
  return intl.formatList(names, { type: 'conjunction' });
}
