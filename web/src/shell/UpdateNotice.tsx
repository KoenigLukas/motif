import { useEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import { readNewerPage } from '../api';
import { useToast } from '../components';
import type { LiveConnection } from '../live';

/**
 * Tells in the row of messages that the server gives out newer pages than this tab runs, and offers to reload
 * (FEAT-223). An update restarts the server, so each opening of the live connection asks once. The tab never reloads
 * by itself for it: a form may be half filled (a page that is gone is another matter: `loadLater`). Closed, the message
 * comes back only with the next update.
 */
export function UpdateNotice({ connection }: { readonly connection: LiveConnection }) {
  const intl = useIntl();
  const { addToast } = useToast();
  const closed = useRef<string | null>(null);
  const title = intl.formatMessage({ id: 'shell.updated.title' });
  const body = intl.formatMessage({ id: 'shell.updated.body' });
  const reload = intl.formatMessage({ id: 'shell.updated.reload' });

  useEffect(() => {
    let asked = new AbortController();
    const unsubscribe = connection.subscribe({
      onOpened: () => {
        asked.abort();
        asked = new AbortController();
        const { signal } = asked;
        void readNewerPage(signal).then((page) => {
          if (signal.aborted || page === null || page === closed.current) return;
          addToast({
            id: 'motif-updated',
            variant: 'info',
            title,
            body,
            persistent: true,
            keepsPlace: true,
            action: { label: reload, onPress: () => window.location.reload() },
            onDismiss: () => {
              closed.current = page;
            },
          });
        });
      },
    });
    return () => {
      asked.abort();
      unsubscribe();
    };
  }, [connection, addToast, title, body, reload]);
  return null;
}
