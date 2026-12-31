import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useErrorToast, useToast } from '../../components';
import { useSession } from '../../session/SessionContext';

// Only the last correction can be taken back, so its message takes the place of the one before.
const SAVED = 'music.saved';

/** Says that songs were corrected and offers to take it back. */
export function useSaved(changed: () => void) {
  const intl = useIntl();
  const { api } = useSession();
  const { addToast } = useToast();
  const failed = useErrorToast();
  return (title: string, onUndone?: () => void) => {
    const undo = async () => {
      if (!api) return;
      const result = await callApi(() => api.client.POST('/music/tags/undo'));
      if (!result.ok) {
        failed(result.error);
        return;
      }
      addToast({ id: SAVED, variant: 'success', title: intl.formatMessage({ id: 'music.correct.undone' }) });
      changed();
      onUndone?.();
    };
    addToast({ id: SAVED, variant: 'success', title, action: { label: intl.formatMessage({ id: 'music.correct.undo' }), onPress: () => void undo() } });
  };
}
