import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../api';
import { useToast, type ToastInput } from '../../components';
import { useSession } from '../../session/SessionContext';
import { originNameOf, placed } from '../playback/originNames';

export interface LateNotice {
  /** The component is still in the page: what it has to say belongs there. */
  readonly isHere: () => boolean;
  /** The user who was signed in when the component came is still the one who reads this tab. */
  readonly isSameUser: () => boolean;
  /** Adds a toast, unless that user is gone. */
  readonly tell: (toast: ToastInput) => void;
  /** Shows a failure in place, or tells it as a toast with the place in its title once the component has gone. */
  readonly report: <T extends ToastInput>(session: Pick<PlaybackSession, 'id' | 'originName'>, notice: T, showInPlace: (notice: T) => void) => void;
}

/**
 * For the answer to a request that may outlive its place on the page: every room plays its own music, so
 * the user switches while a request runs, and its failure must still reach them, once. Of a playback that
 * has ended meanwhile the shell already tells the end. After the sign-out nothing is told: the next user
 * of the tab would read it.
 */
export function useLateNotice(): LateNotice {
  const intl = useIntl();
  const { login, shellReads } = useSession();
  const { addToast } = useToast();
  const [since] = useState(login);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const isHere = useCallback(() => mounted.current, []);
  const isSameUser = useCallback(() => since !== null && login() === since, [login, since]);
  const tell = useCallback(
    (toast: ToastInput) => {
      if (isSameUser()) addToast(toast);
    },
    [addToast, isSameUser],
  );
  const report = useCallback<LateNotice['report']>(
    (session, notice, showInPlace) => {
      if (mounted.current) {
        showInPlace(notice);
        return;
      }
      void (async () => {
        const list = await shellReads.sessions();
        const isOver =
          typeof list !== 'boolean' &&
          list.ok &&
          !list.data.items.some(({ id, lifecycle }) => id === session.id && lifecycle !== 'ending');
        if (isOver) return;
        const { variant, title, body } = notice;
        tell({ variant, title: placed(originNameOf(intl, session), title), ...(body ? { body } : {}) });
      })();
    },
    [intl, shellReads, tell],
  );
  return useMemo(() => ({ isHere, isSameUser, tell, report }), [isHere, isSameUser, tell, report]);
}
