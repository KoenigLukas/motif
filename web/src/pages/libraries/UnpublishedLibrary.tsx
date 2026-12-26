import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Library } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Alert, Button, ErrorAlert } from '../../components';
import type { NormalizedApiError } from '../../errors';
import styles from './UnpublishedLibrary.module.css';

export interface UnpublishedLibraryProps {
  readonly library: Library;
  /**
   * The server answered: read the libraries again. After a failure too, as the call may have been applied.
   * `hasFocus`: the focus is still on the button, which goes with the notice.
   */
  readonly onAnswer: (isPublished: boolean, hasFocus: boolean) => Promise<unknown>;
}

/**
 * What an administrator finds at an unpublished library wherever music is chosen (browse-library BL-4a,
 * library-files LF-2a): why nothing plays from it, who will see it once it is published (FR-AUDIO-012), and the button that does it.
 */
export function UnpublishedLibrary({ library, onAnswer }: UnpublishedLibraryProps) {
  const intl = useIntl();
  const { api, refreshMe } = useSession();
  const noticeRef = useRef<HTMLDivElement>(null);
  const isSending = useRef(false);
  const [isPending, setIsPending] = useState(false);
  const [error, setError] = useState<NormalizedApiError | null>(null);

  const publish = async () => {
    if (!api || isSending.current) return;
    isSending.current = true;
    setIsPending(true);
    setError(null);
    const result = await callApi(() =>
      api.client.POST('/libraries/{libraryId}/publish', {
        params: { path: { libraryId: library.id } },
        body: { audienceAcknowledged: true },
      }),
    );
    if (!result.ok) {
      setError(result.error);
      if (result.error.code === 'forbidden') void refreshMe();
    }
    await onAnswer(result.ok, noticeRef.current?.contains(document.activeElement) === true);
    isSending.current = false;
    setIsPending(false);
  };

  return (
    <div ref={noticeRef} className={styles.unpublished}>
      <Alert
        variant="info"
        title={intl.formatMessage({ id: 'libraries.pane.notPublished' }, { name: library.name })}
        body={intl.formatMessage({ id: 'libraries.pane.publishAudience' })}
      />
      {error ? <ErrorAlert error={error} /> : null}
      <Button variant="secondary" isPending={isPending} onPress={() => void publish()}>
        {intl.formatMessage({ id: isPending ? 'admin.libraries.action.publishing' : 'admin.libraries.action.publishConfirm' })}
      </Button>
    </div>
  );
}
