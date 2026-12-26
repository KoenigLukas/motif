import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type ReactNode,
} from 'react';
import { useIntl } from 'react-intl';
import {
  AlertErrorIcon,
  AlertInfoIcon,
  AlertSuccessIcon,
  AlertWarningIcon,
  CloseIcon,
} from '../icons';
import { Button } from './Button';
import { joinClasses } from './classNames';
import { IconButton } from './IconButton';
import styles from './Toast.module.css';

export const DEFAULT_TOAST_DURATION_MS = 6000;
/** Toasts of one `mergeKey` added within this time become one (live-updates flow N4). */
export const TOAST_MERGE_WINDOW_MS = 1000;

export type ToastVariant = 'success' | 'info' | 'warning' | 'danger' | 'error';

export interface ToastAction {
  label: string;
  onPress: () => void;
}

export interface ToastInput {
  id?: string;
  variant: ToastVariant;
  title: string;
  body?: string;
  action?: ToastAction;
  durationMs?: number;
  /** Stays until dismissed, like an error toast (A24). Default true for warnings; pass false to auto-dismiss. */
  persistent?: boolean;
  /**
   * Merges toasts of one kind added within TOAST_MERGE_WINDOW_MS of the first into one toast.
   * With `mergeTitle`, the caller composes the text from the count ("2 speakers are offline.").
   */
  mergeKey?: string;
  mergeTitle?: (count: number) => string;
}

export interface ToastRecord extends ToastInput {
  id: string;
  revision: number;
}

export interface ToastContextValue {
  toasts: ToastRecord[];
  addToast: (toast: ToastInput) => string;
  dismissToast: (id: string) => void;
  clearToasts: () => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

function isErrorVariant(variant: ToastVariant): boolean {
  return variant === 'danger' || variant === 'error';
}

function normalizeStyleKey(variant: ToastVariant): 'Success' | 'Info' | 'Warning' | 'Danger' {
  switch (variant) {
    case 'success':
      return 'Success';
    case 'info':
      return 'Info';
    case 'warning':
      return 'Warning';
    case 'danger':
    case 'error':
      return 'Danger';
  }
}

function renderToastIcon(variant: ToastVariant) {
  switch (variant) {
    case 'success':
      return <AlertSuccessIcon />;
    case 'info':
      return <AlertInfoIcon />;
    case 'warning':
      return <AlertWarningIcon />;
    case 'danger':
    case 'error':
      return <AlertErrorIcon />;
  }
}

interface ToastItemProps {
  toast: ToastRecord;
  onDismiss: (id: string) => void;
}

function ToastItem({ toast, onDismiss }: ToastItemProps) {
  const intl = useIntl();
  const isError = isErrorVariant(toast.variant);
  const persistent = toast.persistent ?? toast.variant === 'warning';
  const effectiveDuration = isError || persistent
    ? null
    : Math.max(toast.durationMs ?? DEFAULT_TOAST_DURATION_MS, DEFAULT_TOAST_DURATION_MS);

  const remainingRef = useRef<number>(effectiveDuration ?? 0);
  const startedAtRef = useRef<number | null>(null);
  const timerRef = useRef<number | null>(null);
  const hoveredRef = useRef(false);
  const focusedRef = useRef(false);

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const scheduleTimer = useCallback(() => {
    if (effectiveDuration === null || hoveredRef.current || focusedRef.current) {
      return;
    }
    clearTimer();
    startedAtRef.current = Date.now();
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      startedAtRef.current = null;
      onDismiss(toast.id);
    }, remainingRef.current);
  }, [clearTimer, effectiveDuration, onDismiss, toast.id]);

  const pauseTimer = useCallback(() => {
    if (effectiveDuration === null || timerRef.current === null) {
      return;
    }
    clearTimer();
    if (startedAtRef.current !== null) {
      const elapsed = Date.now() - startedAtRef.current;
      remainingRef.current = Math.max(0, remainingRef.current - elapsed);
      startedAtRef.current = null;
    }
  }, [clearTimer, effectiveDuration]);

  useEffect(() => {
    scheduleTimer();
    return clearTimer;
  }, [scheduleTimer, clearTimer]);

  const handleMouseEnter = () => {
    hoveredRef.current = true;
    pauseTimer();
  };

  const handleMouseLeave = () => {
    hoveredRef.current = false;
    scheduleTimer();
  };

  const handleFocus = () => {
    focusedRef.current = true;
    pauseTimer();
  };

  const handleBlur = (event: FocusEvent<HTMLDivElement>) => {
    if (event.currentTarget.contains(event.relatedTarget as Node | null)) {
      return;
    }
    focusedRef.current = false;
    scheduleTimer();
  };

  const styleKey = normalizeStyleKey(toast.variant);

  return (
    <div
      className={joinClasses(styles.toast, styles[`toast${styleKey}`])}
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
      onFocus={handleFocus}
      onBlur={handleBlur}
    >
      <span
        className={joinClasses(styles.icon, styles[`icon${styleKey}`])}
        aria-hidden="true"
      >
        {renderToastIcon(toast.variant)}
      </span>
      <div className={styles.body}>
        <p className={styles.title}>{toast.title}</p>
        {toast.body ? <p className={styles.bodyText}>{toast.body}</p> : null}
        {toast.action ? (
          <div className={styles.action}>
            <Button variant="quiet" className={styles.act} onPress={toast.action.onPress}>
              {toast.action.label}
            </Button>
          </div>
        ) : null}
      </div>
      <IconButton
        variant="quiet"
        aria-label={intl.formatMessage({ id: 'components.toast.dismiss' })}
        onPress={() => onDismiss(toast.id)}
        className={styles.dismiss}
      >
        <CloseIcon size="sm" />
      </IconButton>
    </div>
  );
}

export interface ToastRegionProps {
  toasts?: ToastRecord[];
  onDismiss?: (id: string) => void;
  className?: string;
}

/**
 * The live regions of the short messages. The shell gives them a row of their own above the player bar; they are
 * not fixed, so they cover neither the navigation nor the bar.
 */
export function ToastRegion({ toasts: propToasts, onDismiss: propOnDismiss, className }: ToastRegionProps) {
  const ctx = useContext(ToastContext);
  const toasts = propToasts ?? ctx?.toasts ?? [];
  const onDismiss = propOnDismiss ?? ctx?.dismissToast;

  const politeToasts = toasts.filter((t) => !isErrorVariant(t.variant));
  const assertiveToasts = toasts.filter((t) => isErrorVariant(t.variant));

  const handleDismiss = useCallback(
    (id: string) => {
      onDismiss?.(id);
    },
    [onDismiss],
  );

  return (
    <div
      className={joinClasses(styles.regionContainer, toasts.length === 0 && styles.empty, className)}
      data-messages=""
      data-empty={toasts.length === 0 ? '' : undefined}
    >
      <div role="status" aria-live="polite" className={styles.regionGroup}>
        {politeToasts.map((toast) => (
          <ToastItem
            key={`${toast.id}-${toast.revision}`}
            toast={toast}
            onDismiss={handleDismiss}
          />
        ))}
      </div>
      <div role="alert" aria-live="assertive" className={styles.regionGroup}>
        {assertiveToasts.map((toast) => (
          <ToastItem
            key={`${toast.id}-${toast.revision}`}
            toast={toast}
            onDismiss={handleDismiss}
          />
        ))}
      </div>
    </div>
  );
}

export interface ToastProviderProps {
  children: ReactNode;
  renderRegion?: boolean;
}

export function ToastProvider({ children, renderRegion = true }: ToastProviderProps) {
  const [toasts, setToasts] = useState<ToastRecord[]>([]);
  const nextIdRef = useRef(0);
  const nextRevisionRef = useRef(0);
  const mergeRef = useRef(new Map<string, { id: string; count: number; startedAt: number }>());

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const clearToasts = useCallback(() => {
    // No later toast counts on from one that is gone.
    mergeRef.current.clear();
    setToasts([]);
  }, []);

  const addToast = useCallback((input: ToastInput) => {
    nextRevisionRef.current += 1;
    const revision = nextRevisionRef.current;
    let id = input.id ?? `toast-${++nextIdRef.current}`;
    let title = input.title;
    if (input.mergeKey !== undefined) {
      const now = Date.now();
      const open = mergeRef.current.get(input.mergeKey);
      if (open && now - open.startedAt < TOAST_MERGE_WINDOW_MS) {
        open.count += 1;
        id = open.id;
        title = input.mergeTitle ? input.mergeTitle(open.count) : input.title;
      } else {
        mergeRef.current.set(input.mergeKey, { id, count: 1, startedAt: now });
      }
    }
    const record: ToastRecord = { ...input, title, id, revision };

    setToasts((prev) => {
      const existingIndex = prev.findIndex((item) => item.id === id);
      if (existingIndex === -1) {
        return [...prev, record];
      }
      const next = [...prev];
      next[existingIndex] = record;
      return next;
    });

    return id;
  }, []);

  const value = useMemo<ToastContextValue>(
    () => ({ toasts, addToast, dismissToast, clearToasts }),
    [toasts, addToast, dismissToast, clearToasts],
  );

  return (
    <ToastContext.Provider value={value}>
      {children}
      {renderRegion ? <ToastRegion /> : null}
    </ToastContext.Provider>
  );
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error('useToast must be used within a ToastProvider');
  }
  return ctx;
}
