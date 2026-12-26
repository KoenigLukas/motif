import { useCallback, useEffect, useLayoutEffect, useRef, type ForwardedRef } from 'react';
import { useIntl } from 'react-intl';
import vhStyles from './visuallyHidden.module.css';

// React Aria's own isPending announcement is a live-announcer message that points at the button
// with aria-labelledby. When the submit replaces the form, the button is gone and the message
// stays behind as a nameless role="img" (axe role-img-alt). So the pending state is handled here
// and announced as plain text in one persistent live region that outlives every button.
//
// React Aria announces with aria-live="assertive" (role="log"), so this region matches that
// politeness, as a plain atomic div without a role.
const ANNOUNCE_DELAY_MS = 100; // Safari/VoiceOver drops updates to a just-inserted live region.
const CLEAR_DELAY_MS = 7000; // The same lifetime React Aria gives a message.

let region: HTMLElement | null = null;
let fillTimer: number | undefined;
let clearTimer: number | undefined;

function ensureRegion(): HTMLElement | null {
  if (typeof document === 'undefined') return null;
  if (!region || !region.isConnected) {
    region = document.createElement('div');
    region.setAttribute('aria-live', 'assertive');
    region.setAttribute('aria-atomic', 'true');
    region.setAttribute('data-pending-announcer', '');
    region.className = vhStyles.visuallyHidden ?? '';
    document.body.appendChild(region);
  }
  return region;
}

/** Says a text once, for a control whose own name does not tell the news. */
export function announce(text: string): void {
  const target = ensureRegion();
  if (!target) return;
  window.clearTimeout(fillTimer);
  window.clearTimeout(clearTimer);
  target.textContent = '';
  fillTimer = window.setTimeout(() => {
    // The document can be gone by now (a test environment torn down while the timer waited).
    if (typeof window === 'undefined' || !target.isConnected) return;
    target.textContent = text;
    clearTimer = window.setTimeout(() => {
      target.textContent = '';
    }, CLEAR_DELAY_MS);
  }, ANNOUNCE_DELAY_MS);
}

// The same set React Aria keeps while pending (PRESERVED_EVENT_PATTERN): focus and hover stay,
// presses and clicks go.
const KEPT_WHILE_PENDING =
  /Focus|Blur|Hover|Pointer(Enter|Leave|Over|Out)|Mouse(Enter|Leave|Over|Out)/;

function withoutInteractions<T extends object>(props: T): T {
  const copy = { ...(props as Record<string, unknown>) };
  for (const key of Object.keys(copy)) {
    if (key.startsWith('on') && !KEPT_WHILE_PENDING.test(key)) delete copy[key];
  }
  delete copy.href;
  delete copy.target;
  return copy as T;
}

function assignRef<T>(ref: ForwardedRef<T>, value: T | null): void {
  if (typeof ref === 'function') ref(value);
  else if (ref) ref.current = value;
}

interface PendingInput {
  isPending: boolean;
  ref: ForwardedRef<HTMLButtonElement>;
  props: {
    type?: 'button' | 'submit' | 'reset';
    'aria-label'?: string;
    onFocusChange?: (isFocused: boolean) => void;
  };
}

// Shared by Button and IconButton. The returned props go onto the React Aria Button, which never
// sees isPending.
export function usePendingButton({ isPending, ref, props }: PendingInput) {
  const intl = useIntl();
  const node = useRef<HTMLButtonElement | null>(null);
  const focused = useRef(false);
  const wasPending = useRef(isPending);
  const ariaLabel = props['aria-label'];

  const setRefs = useCallback(
    (element: HTMLButtonElement | null) => {
      node.current = element;
      assignRef(ref, element);
    },
    [ref],
  );

  // Created on the first mount so it is long in the document before the first announcement.
  useEffect(() => {
    ensureRegion();
  }, []);

  // React Aria writes data-pending from isPending, which it no longer gets, so the attribute the
  // styles and tests use is set on the element here.
  useLayoutEffect(() => {
    const element = node.current;
    if (!element) return;
    if (isPending) {
      element.setAttribute('data-pending', 'true');
      element.setAttribute('aria-busy', 'true');
    } else {
      element.removeAttribute('data-pending');
      element.removeAttribute('aria-busy');
    }
  }, [isPending]);

  useEffect(() => {
    if (focused.current && isPending !== wasPending.current) {
      const label = ariaLabel ?? node.current?.textContent?.trim();
      announce(
        isPending
          ? intl.formatMessage(
              { id: 'components.pendingButton.loading' },
              { label: label || intl.formatMessage({ id: 'components.pendingButton.button' }) },
            )
          : label || intl.formatMessage({ id: 'common.action.done' }),
      );
    }
    wasPending.current = isPending;
  }, [isPending, ariaLabel, intl]);

  const onFocusChange = (isFocused: boolean) => {
    focused.current = isFocused;
    props.onFocusChange?.(isFocused);
  };

  return {
    ref: setRefs,
    withInteractions: <T extends object>(rest: T): T =>
      isPending ? withoutInteractions(rest) : rest,
    pendingProps: isPending
      ? { type: props.type === 'submit' ? ('button' as const) : props.type, 'aria-disabled': true }
      : {},
    onFocusChange,
  };
}
