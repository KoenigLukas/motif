import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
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
import { networkErrorTitle } from '../errors';
import { mainHeading } from '../hooks/useFocusHelpers';
import { Button } from './Button';
import { DetailsDisclosure } from './DetailsDisclosure';
import { joinClasses } from './classNames';
import { IconButton } from './IconButton';
import styles from './Toast.module.css';

export const DEFAULT_TOAST_DURATION_MS = 6000;
/** A success toast that is only its title: nothing more to read or press (A24). */
export const PLAIN_SUCCESS_TOAST_DURATION_MS = 3000;
/** Toasts of one `mergeKey` added within this time become one (live-updates flow N4). */
export const TOAST_MERGE_WINDOW_MS = 1000;

export type ToastVariant = 'success' | 'info' | 'warning' | 'danger' | 'error';

export interface ToastAction {
  label: string;
  onPress: () => void;
  /** The action runs: the button shows it and takes no second press. */
  isPending?: boolean;
}

export interface ToastInput {
  id?: string;
  variant: ToastVariant;
  title: string;
  body?: string;
  /** The code or cause behind a collapsed "Details" (M2). */
  details?: string;
  action?: ToastAction;
  /** Called when the message is closed or its time is over, not when its component takes it back. */
  onDismiss?: () => void;
  /** New words for the message with this `id` take the place of the old ones without a new entrance. */
  keepsPlace?: boolean;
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

/** The shortest time a toast that closes by itself stays; a longer `durationMs` wins. */
function minimumDuration(toast: ToastRecord): number {
  const plainSuccess = toast.variant === 'success' && !toast.body && !toast.action;
  return plainSuccess ? PLAIN_SUCCESS_TOAST_DURATION_MS : DEFAULT_TOAST_DURATION_MS;
}

/** Whether the message stays until it is closed: errors always, warnings unless they say otherwise (A24). */
function isLasting(toast: ToastRecord): boolean {
  return isErrorVariant(toast.variant) || (toast.persistent ?? toast.variant === 'warning');
}

/**
 * What stays is shown once: the same words told by several requests are one message, and so is
 * everything that says the server cannot be reached. Its action runs the action of each.
 */
export function groupToasts(toasts: readonly ToastRecord[], connectionTitle: string): ToastRecord[][] {
  const groups = new Map<string, ToastRecord[]>();
  for (const toast of toasts) {
    const key = !isLasting(toast)
      ? `one ${toast.id}`
      : toast.title === connectionTitle
        ? 'connection'
        : `${normalizeStyleKey(toast.variant)} ${toast.title} ${toast.body ?? ''}`;
    groups.set(key, [...(groups.get(key) ?? []), toast]);
  }
  return [...groups.values()];
}

/** One message for a group: the words of the first that has them. */
function mergedToast(group: readonly ToastRecord[]): ToastRecord {
  const [first] = group as readonly [ToastRecord];
  if (group.length === 1) {
    return first;
  }
  const actions = group.flatMap(({ action }) => (action ? [action] : []));
  const [action] = actions;
  return {
    ...first,
    body: group.find(({ body }) => body)?.body,
    details: group.find(({ details }) => details)?.details,
    action: action && {
      label: action.label,
      isPending: actions.some(({ isPending }) => isPending),
      onPress: () => actions.forEach(({ onPress }) => onPress()),
    },
  };
}

interface ToastItemProps {
  toast: ToastRecord;
  onDismiss: () => void;
}

function ToastItem({ toast, onDismiss }: ToastItemProps) {
  const intl = useIntl();
  const itemRef = useRef<HTMLDivElement>(null);
  // The latest: the timer runs on when the words of a message change.
  const onDismissRef = useRef(onDismiss);
  useLayoutEffect(() => {
    onDismissRef.current = onDismiss;
  });
  // A message that goes with the focus in it hands the focus to the page (A4). The cleanup runs while it is still in the page.
  useLayoutEffect(() => {
    const item = itemRef.current;
    return () => {
      if (item?.contains(document.activeElement)) {
        window.setTimeout(() => {
          if (document.activeElement === null || document.activeElement === document.body) mainHeading()?.focus();
        }, 0);
      }
    };
  }, []);
  const effectiveDuration = isLasting(toast)
    ? null
    : Math.max(toast.durationMs ?? 0, minimumDuration(toast));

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
      onDismissRef.current();
    }, remainingRef.current);
  }, [clearTimer, effectiveDuration]);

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
      ref={itemRef}
      className={styles.toast}
      data-message={normalizeStyleKey(toast.variant).toLowerCase()}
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
        <div className={styles.words}>
          <p className={styles.title}>{toast.title}</p>
          {toast.body ? <p className={styles.bodyText}>{toast.body}</p> : null}
        </div>
        {toast.action ? (
          <Button variant="quiet" className={styles.act} isPending={toast.action.isPending} onPress={toast.action.onPress}>
            {toast.action.label}
          </Button>
        ) : null}
        {toast.details ? <DetailsDisclosure details={toast.details} className={styles.details} /> : null}
      </div>
      <IconButton
        variant="quiet"
        aria-label={intl.formatMessage({ id: 'components.toast.dismiss' })}
        onPress={onDismiss}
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

  const connectionTitle = networkErrorTitle(useIntl());
  const groups = groupToasts(toasts, connectionTitle);

  const items = (isWanted: (toast: ToastRecord) => boolean) =>
    groups
      .filter(([first]) => first !== undefined && isWanted(first))
      .map((group) => {
        const toast = mergedToast(group);
        return (
          <ToastItem
            key={`${toast.id}-${toast.revision}`}
            toast={toast}
            onDismiss={() =>
              group.forEach((each) => {
                onDismiss?.(each.id);
                each.onDismiss?.();
              })
            }
          />
        );
      });

  return (
    <div
      className={joinClasses(styles.regionContainer, toasts.length === 0 && styles.empty, className)}
      data-messages=""
      data-empty={toasts.length === 0 ? '' : undefined}
    >
      <div role="status" aria-live="polite" className={styles.regionGroup}>
        {items(({ variant }) => !isErrorVariant(variant))}
      </div>
      <div role="alert" aria-live="assertive" className={styles.regionGroup}>
        {items(({ variant }) => isErrorVariant(variant))}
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
      const { revision: shown } = prev[existingIndex]!;
      next[existingIndex] = input.keepsPlace ? { ...record, revision: shown } : record;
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

/** The same without a provider around it: null then. */
export const useOptionalToast = (): ToastContextValue | null => useContext(ToastContext);

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error('useToast must be used within a ToastProvider');
  }
  return ctx;
}
