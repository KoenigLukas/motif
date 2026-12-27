import { useEffect, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import type { ApiResult } from '../../api';
import type { ConfirmDialogError } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import { errorTextFor } from '../shared/errorText';
import { useLateNotice } from '../shared/useLateNotice';

/** Reads again when the window comes back, for a list no stream event names. */
export function useRereadOnReturn(refresh: () => Promise<unknown>): void {
  useEffect(() => {
    const reread = () => {
      if (document.visibilityState !== 'hidden') {
        void refresh();
      }
    };
    window.addEventListener('focus', reread);
    document.addEventListener('visibilitychange', reread);
    return () => {
      window.removeEventListener('focus', reread);
      document.removeEventListener('visibilitychange', reread);
    };
  }, [refresh]);
}

export interface RowRemovalOptions<T> {
  readonly refresh: () => Promise<unknown>;
  /** The delete request for one row. */
  readonly send: (row: T) => Promise<ApiResult<unknown>>;
  /** The toast of a removed row. */
  readonly removedText: string;
}

/**
 * Remove of one row of a profile pane, after a confirmation. A removed row is told in a toast; a
 * `404` closes the dialog and is left in `gone` for the pane to say; another failure stays in the
 * dialog, or is told as a toast when the pane has gone.
 */
export function useRowRemoval<T>({ refresh, send, removedText }: RowRemovalOptions<T>) {
  const intl = useIntl();
  const late = useLateNotice();
  const requestFocus = useFocusRequest();
  const { focusSoon } = useFocusHelpers();
  const [asked, setAsked] = useState<T | null>(null);
  const [dialogError, setDialogError] = useState<ConfirmDialogError | null>(null);
  const [isConfirming, setIsConfirming] = useState(false);
  const [gone, setGone] = useState<NormalizedApiError | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const noticeRef = useRef<HTMLDivElement>(null);

  const cancel = () => {
    setAsked(null);
    setDialogError(null);
  };

  const confirm = async () => {
    if (!asked || isConfirming) {
      return;
    }
    setGone(null);
    setDialogError(null);
    setIsConfirming(true);
    try {
      const result = await send(asked);
      if (result.ok) {
        cancel();
        await refresh();
        late.tell({ variant: 'success', title: removedText });
        // The row with the trigger is gone; focus goes to the heading of the pane, or of the page
        // when the pane went with its last row.
        if (late.isHere()) {
          focusSoon(() => headingRef.current ?? mainHeading());
        }
        return;
      }
      void refresh();
      if (result.error.code === 'not_found') {
        cancel();
        setGone(result.error);
        requestFocus(() => noticeRef.current ?? headingRef.current);
        return;
      }
      if (!late.isHere()) {
        late.tell({ variant: 'danger', title: errorTextFor(intl, result.error) });
        return;
      }
      setDialogError({
        message: errorTextFor(intl, result.error),
        details: result.error.detailsText ?? undefined,
      });
    } finally {
      setIsConfirming(false);
    }
  };

  return { asked, ask: setAsked, cancel, confirm, dialogError, isConfirming, gone, headingRef, noticeRef };
}
