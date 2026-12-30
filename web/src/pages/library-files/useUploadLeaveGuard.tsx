import { useCallback, useEffect, useRef, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { NavigationType, useBlocker, type BlockerFunction } from 'react-router';
import { ConfirmDialog, useLeaveAnswer } from '../../components';

/**
 * LF-7: leaving the page while uploads run asks "Uploads are still running. Leave this page and
 * cancel them?"; Leave cancels them and goes on. Covered: every router navigation to another path
 * (links, browser Back and Forward), through `useBlocker`, and reload and close (the browser's own prompt). A folder change inside the page
 * keeps the uploads (same path). Replacing navigations pass: Sign out and the session ending go to
 * the sign-in screen with `replace`; unmounting for them, or any other reason, cancels the uploads
 * without a question, since they cannot go on. Needs a data router.
 * Returns the dialog of the question: render it once in the page.
 */
export function useUploadLeaveGuard(active: boolean, cancelAll: () => void): ReactNode {
  const intl = useIntl();
  const latest = useRef({ active, cancelAll });
  useEffect(() => {
    latest.current = { active, cancelAll };
  });

  // Any exit that is not the Leave question ends the uploads with the page.
  useEffect(
    () => () => {
      if (latest.current.active) {
        latest.current.cancelAll();
      }
    },
    [],
  );

  const shouldBlock = useCallback<BlockerFunction>(
    ({ currentLocation, nextLocation, historyAction }) =>
      active && historyAction !== NavigationType.Replace && nextLocation.pathname !== currentLocation.pathname,
    [active],
  );
  const blocker = useBlocker(shouldBlock);
  const { stay, leave } = useLeaveAnswer(blocker);

  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, [active]);

  const dialog =
    blocker.state !== 'blocked' ? null : (
      <ConfirmDialog
        isOpen
        title={intl.formatMessage({ id: 'libraries.files.leaveTitle' })}
        description={intl.formatMessage({ id: 'libraries.files.leaveBody' })}
        confirmLabel={intl.formatMessage({ id: 'libraries.files.leaveLeave' })}
        cancelLabel={intl.formatMessage({ id: 'libraries.files.leaveStay' })}
        onCancel={stay}
        onConfirm={() => leave(cancelAll)}
      />
    );
  return dialog;
}
