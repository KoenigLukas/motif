import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { AlertInfoIcon, AlertSuccessIcon, CopyIcon } from '../icons';
import { Button } from './Button';
import { joinClasses } from './classNames';
import { COPIED_RESET_MS } from './OneTimeSecret';
import styles from './KeyValueList.module.css';

const THIN_SPACE = ' ';
const PREFIX = 'sha256:';

/** Splits a contract fingerprint ("sha256:" + 64 hex digits) into its prefix and groups of four. */
export function fingerprintGroups(fingerprint: string): { prefix: string; groups: string[] } {
  const hasPrefix = fingerprint.startsWith(PREFIX);
  const digits = hasPrefix ? fingerprint.slice(PREFIX.length) : fingerprint;
  return { prefix: hasPrefix ? PREFIX : '', groups: digits.match(/.{1,4}/g) ?? [] };
}

export interface FingerprintProps {
  /** The exact contract string, for example "sha256:ab12...". Copy copies it without spaces. */
  value: string;
  /** Accessible name of the Copy button, for example "Copy server fingerprint". */
  copyLabel?: string;
  className?: string;
}

/**
 * Fingerprint in a monospace block: prefix and groups of four digits separated by thin spaces, wrapping only at
 * group boundaries; each group is its own text run. Copy announces "Copied" and never the value (S5; ADR 0015).
 */
export function Fingerprint({ value, copyLabel, className }: FingerprintProps) {
  const intl = useIntl();
  const { prefix, groups } = fingerprintGroups(value);
  const [state, setState] = useState<'idle' | 'copied' | 'unavailable'>('idle');
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);

  async function copy() {
    clearTimeout(timer.current);
    setState('idle');
    try {
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
        throw new Error('clipboard unavailable');
      }
      await navigator.clipboard.writeText(value);
      setState('copied');
      timer.current = setTimeout(() => setState('idle'), COPIED_RESET_MS);
    } catch {
      setState('unavailable');
    }
  }

  return (
    <div className={joinClasses(styles.copyRow, className)}>
      <code className={styles.fingerprint} data-testid="fingerprint-value">
        {prefix ? <span className={styles.prefix}>{prefix}</span> : null}
        {groups.map((group, index) => (
          <span key={index} data-group="">
            {group}
            {index < groups.length - 1 ? THIN_SPACE : ''}
          </span>
        ))}
      </code>
      <Button variant="secondary" aria-label={copyLabel ?? intl.formatMessage({ id: 'components.fingerprint.copyLabel' })}
        onPress={() => void copy()}
      >
        <CopyIcon size="sm" />
        {intl.formatMessage({ id: 'common.action.copy' })}
      </Button>
      <p role="status" className={styles.status}>
        {state === 'copied' ? (
          <>
            <AlertSuccessIcon size="sm" />
            {intl.formatMessage({ id: 'common.state.copied' })}
          </>
        ) : null}
        {state === 'unavailable' ? (
          <>
            <AlertInfoIcon size="sm" />
            {intl.formatMessage({ id: 'components.fingerprint.copyUnavailable' })}
          </>
        ) : null}
      </p>
    </div>
  );
}

export interface KeyValueItem {
  label: string;
  /** Plain value or any node. Ignored when `fingerprint` is set. */
  value?: ReactNode;
  /** Renders the value as a copyable fingerprint. */
  fingerprint?: string;
  copyLabel?: string;
}

export interface KeyValueListProps {
  items: KeyValueItem[];
  /** One column at all widths (the pending-speaker sheet). */
  stack?: boolean;
  className?: string;
}

/** Semantic `<dl>` of label and value pairs (speaker details, fingerprints). */
export function KeyValueList({ items, stack = false, className }: KeyValueListProps) {
  return (
    <dl className={joinClasses(styles.list, stack && styles.stack, className)}>
      {items.map((item) => (
        <div key={item.label} className={styles.pair}>
          <dt className={styles.term}>{item.label}</dt>
          <dd className={styles.desc}>
            {item.fingerprint !== undefined ? (
              <Fingerprint value={item.fingerprint} copyLabel={item.copyLabel ?? `Copy ${item.label.toLowerCase()}`} />
            ) : (
              item.value
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}
