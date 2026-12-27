import { createContext, forwardRef, useContext, useEffect, useId, useLayoutEffect, useRef } from 'react';
import { Alert, type AlertProps } from './Alert';
import { useOptionalToast } from './Toast';

/**
 * Where a failure is told (D-277). "row": in the row of messages above the player bar, on every page of the shell.
 * "place": where it happened, in a dialog (which covers the row) and on the pages before the sign-in.
 */
export type MessagePlace = 'row' | 'place';

const MessagePlaceContext = createContext<MessagePlace>('place');

export const MessagePlaceProvider = MessagePlaceContext.Provider;

/** The row needs its provider; without one a message stays where it is. */
export function useMessagePlace(): MessagePlace {
  const place = useContext(MessagePlaceContext);
  const hasRow = useOptionalToast() !== null;
  return hasRow ? place : 'place';
}

export interface MessageProps extends AlertProps {
  /** In place, a box around the alert takes the focus (`ref`) after a failed submit (A15). In the row the ref stays empty. */
  readonly focusable?: boolean;
}

/**
 * Tells that something failed, as a notification that stays until it is closed, the component takes it back or the
 * words change. For a fault that has just happened; what stays true of a thing on the page is an `Alert`.
 */
export const Message = forwardRef<HTMLDivElement, MessageProps>(function Message({ focusable = false, ...props }, ref) {
  if (useMessagePlace() === 'row') {
    return <RowMessage {...props} />;
  }
  return focusable ? (
    <div ref={ref} tabIndex={-1}>
      <Alert {...props} />
    </div>
  ) : (
    <Alert {...props} />
  );
});

function RowMessage(props: AlertProps) {
  const { variant, title, body, details, action } = props;
  const toast = useOptionalToast();
  const addToast = toast?.addToast;
  const dismissToast = toast?.dismissToast;
  const id = useId();
  const latest = useRef(props);
  useLayoutEffect(() => {
    latest.current = props;
  });
  // The words the user has closed: they come back only as other words, or with the next failure.
  const words = `${variant} ${title} ${body ?? ''}`;
  const closed = useRef<string | null>(null);
  const actionLabel = action?.label;
  const isPending = action?.isPending;

  useEffect(() => {
    if (closed.current === words) return;
    addToast?.({
      id,
      variant,
      title,
      body,
      details,
      keepsPlace: true,
      action:
        actionLabel === undefined
          ? undefined
          : { label: actionLabel, isPending, onPress: () => latest.current.action?.onPress() },
      onDismiss: () => {
        closed.current = words;
        latest.current.onDismiss?.();
      },
    });
  }, [addToast, id, words, variant, title, body, details, actionLabel, isPending]);
  useEffect(() => () => dismissToast?.(id), [dismissToast, id]);
  return null;
}
