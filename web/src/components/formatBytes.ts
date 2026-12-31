import type { IntlShape } from 'react-intl';

/** "640 kB", "84 MB", "1.2 GB". */
export function formatBytes(intl: IntlShape, bytes: number): string {
  const [unit, size] = bytes >= 1e9 ? (['gigabyte', 1e9] as const) : bytes >= 1e6 || bytes === 0 ? (['megabyte', 1e6] as const) : (['kilobyte', 1e3] as const);
  const value = bytes / size;
  return intl.formatNumber(value, { style: 'unit', unit, maximumFractionDigits: value < 10 ? 1 : 0 });
}
