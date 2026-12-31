import { useIntl } from 'react-intl';
import { callApi, type MusicSpelling, noClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import { useMusic } from './musicContext';
import { useSaved } from './useSaved';

/** Gives an artist or a genre another name in all songs; the answer has the key it goes by now. */
export function useRename() {
  const intl = useIntl();
  const { api } = useSession();
  const { changed } = useMusic();
  const saved = useSaved(changed);
  return async (kind: MusicSpelling['kind'], names: string[], name: string, onUndone?: () => void) => {
    const result = await (api ? callApi(() => api.client.PUT('/music/names', { body: { kind, names, name } })) : noClient());
    if (result.ok) {
      saved(intl.formatMessage({ id: 'music.rename.done' }, { count: result.data.songs, name }), onUndone);
      changed();
    }
    return result;
  };
}
