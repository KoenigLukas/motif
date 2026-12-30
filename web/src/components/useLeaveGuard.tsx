import { useCallback, useEffect, useRef, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { NavigationType, useBlocker, type Blocker, type BlockerFunction } from 'react-router';
import { ConfirmDialog } from './ConfirmDialog';

/**
 * The two answers to a leave question. The first one counts: the dialog stays for a moment after it, and
 * React Router throws when a navigation is answered twice.
 */
export function useLeaveAnswer(blocker: Blocker): { readonly stay: () => void; readonly leave: (first?: () => void) => void } {
  const answered = useRef<Blocker | null>(null);
  const once = (answer: () => void) => {
    if (answered.current === blocker) return;
    answered.current = blocker;
    answer();
  };
  return {
    stay: () => once(() => blocker.reset?.()),
    leave: (first) =>
      once(() => {
        first?.();
        blocker.proceed?.();
      }),
  };
}

/**
 * Leave guard for unsaved edits (CD4 UD-6, GE-6, Q4). While `isDirty` it registers `beforeunload`
 * (reload, close, another address) and blocks router navigations that leave the page (another
 * path or query): in-app links and the browser Back and Forward buttons. The returned dialog asks
 * "Leave without saving?" with Stay (focused) and Leave; Leave goes on with the navigation. Render
 * the returned node once in the page. Needs a data router (`useBlocker`).
 *
 * Replacing navigations pass: the session's own (sign-out and session end go to the sign-in
 * screen with `replace`, and discard the edits without the guard, FR-APP-005) and the page's
 * redirects after the item is gone.
 */
export function useLeaveGuard(isDirty: boolean, description: string): ReactNode {
  const intl = useIntl();
  const shouldBlock = useCallback<BlockerFunction>(
    ({ currentLocation, nextLocation, historyAction }) =>
      isDirty &&
      historyAction !== NavigationType.Replace &&
      // A link to the same page (or a hash on it) does not leave it.
      (nextLocation.pathname !== currentLocation.pathname || nextLocation.search !== currentLocation.search),
    [isDirty],
  );
  const blocker = useBlocker(shouldBlock);
  const { stay, leave } = useLeaveAnswer(blocker);

  useEffect(() => {
    if (!isDirty) {
      return undefined;
    }
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      // Some browsers still need a returnValue to show their own prompt.
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, [isDirty]);

  if (blocker.state !== 'blocked') {
    return null;
  }
  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'components.leaveGuard.title' })}
      description={description}
      confirmLabel={intl.formatMessage({ id: 'components.leaveGuard.leave' })}
      cancelLabel={intl.formatMessage({ id: 'components.leaveGuard.stay' })}
      onCancel={stay}
      onConfirm={() => leave()}
    />
  );
}
