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

/** Local time with seconds; a line that is not from today shows its date first (SK-25). */
export function formatLineTime(intl: IntlShape, iso: string, now: Date = new Date()): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toDateString() === now.toDateString()
    ? intl.formatTime(date, { timeStyle: 'medium' })
    : intl.formatDate(date, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      });
}
