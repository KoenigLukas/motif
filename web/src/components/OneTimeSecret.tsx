import { useEffect, useId, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { AlertInfoIcon,AlertSuccessIcon, AlertWarningIcon, CopyIcon } from '../icons';
import { Button } from './Button';
import { joinClasses } from './classNames';
import styles from './OneTimeSecret.module.css';
import vhStyles from './visuallyHidden.module.css';

export interface OneTimeSecretProps {
  /** Visible label of the value, for example "Reset code" or "Invitation link". */
  label: string;
  /** The secret. Kept in memory only: never written to storage, the URL or the console (FR-APP-012). */
  value: string;
  /** Warning shown above the value, for example "Write this reset code down now ...". */
  warning?: string;
  /** Accessible name of the Copy button, for example "Copy reset code". The visible text is "Copy". */
  copyLabel?: string;
  /** "code" (large) or "link" (small, wraps). */
  kind?: 'code' | 'link';
  /** Hides the label visually (kept for screen readers) when the page heading already names the value. */
  hideLabel?: boolean;
  className?: string;
}

type CopyState = 'idle' | 'copied' | 'unavailable';

/** The "Copied" state returns to idle after this long, so the next press is announced again. */
export const COPIED_RESET_MS = 4000;

/**
 * Read-only secret with a Copy button. The role="status" region exists before its
 * text changes (A14) and announces only "Copied" or the fallback, never the value (S5).
 */
export function OneTimeSecret({
  label,
  value,
  warning,
  copyLabel,
  kind = 'code',
  hideLabel = false,
  className,
}: OneTimeSecretProps) {
  const intl = useIntl();
  const copyName =
    copyLabel ??
    intl.formatMessage(
      { id: 'components.oneTimeSecret.copyLabel' },
      { label, labelLower: label.toLowerCase() },
    );
  const labelId = useId();
  const [state, setState] = useState<CopyState>('idle');
  const valueRef = useRef<HTMLElement>(null);
  const resetTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => () => clearTimeout(resetTimer.current), []);

  function selectValue() {
    const node = valueRef.current;
    const selection = typeof window.getSelection === 'function' ? window.getSelection() : null;
    if (!node || !selection) {
      return;
    }
    const range = document.createRange();
    range.selectNodeContents(node);
    selection.removeAllRanges();
    selection.addRange(range);
  }

  async function copy() {
    clearTimeout(resetTimer.current);
    setState('idle');
    try {
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
        throw new Error('clipboard unavailable');
      }
      await navigator.clipboard.writeText(value);
      setState('copied');
      resetTimer.current = setTimeout(() => setState('idle'), COPIED_RESET_MS);
    } catch {
      setState('unavailable');
      selectValue();
    }
  }

  return (
    <div role="group" aria-labelledby={labelId} className={joinClasses(styles.box, className)}>
      {warning ? (
        <div className={styles.head}>
          <span className={styles.headIcon} aria-hidden="true">
            <AlertWarningIcon size="sm" />
          </span>
          <p className={styles.warning}>{warning}</p>
        </div>
      ) : null}
      <p id={labelId} className={joinClasses(styles.label, hideLabel && vhStyles.visuallyHidden)}>
        {label}
      </p>
      <code
        ref={valueRef}
        className={joinClasses(styles.value, kind === 'link' && styles.link)}
        data-testid="one-time-secret-value"
      >
        {value}
      </code>
      <div className={styles.actions}>
        <Button variant="secondary" aria-label={copyName} onPress={() => void copy()}>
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
              {intl.formatMessage({
                id:
                  kind === 'link'
                    ? 'components.oneTimeSecret.copyUnavailableLink'
                    : 'components.oneTimeSecret.copyUnavailableCode',
              })}
            </>
          ) : null}
        </p>
      </div>
    </div>
  );
}
