import { useIntl } from 'react-intl';
import { callApi, noClient } from '../../api';
import { Link } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import styles from './AdminLibraries.module.css';

/** The blocking sessions of a `library_in_use` refusal (`details.sessionIds`, D-207), or none. */
export function blockingSessionIds(error: NormalizedApiError): readonly string[] {
  return error.kind === 'network' ? [] : (error.details.sessionIds ?? []);
}

export interface LibraryInUseSessionsProps {
  /** The library's name, for the list's label. */
  readonly name: string;
  /** `details.sessionIds` of the refusal. */
  readonly sessionIds: readonly string[];
}

/**
 * The playback that blocks a library change (E5, D-207, libraries Q1): every session of
 * `details.sessionIds` as a link "Playback on Patio" to its session view, named from
 * `listPlaybackSessions`. A session the list no longer holds has ended and is not listed. Until
 * the names are known, or when none is left, the link "Open playback" leads to the list.
 * Key it by the IDs, so a new refusal reads the sessions again.
 */
export function LibraryInUseSessions({ name, sessionIds }: LibraryInUseSessionsProps) {
  const intl = useIntl();
  const { api } = useSession();
  const sessions = useResource(async (signal) => {
    if (!api || sessionIds.length === 0) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/playback/sessions', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const wanted = new Set(sessionIds);
  const blocking = sessions.state.status === 'ready' ? sessions.state.data.filter((s) => wanted.has(s.id)) : [];

  if (blocking.length === 0) {
    return (
      <Link variant="inline" href="/playback">
        {intl.formatMessage({ id: 'admin.libraries.openPlayback' })}
      </Link>
    );
  }
  // A few links in an alert, not an entity list: a labelled group (the list guard keeps lists to SettingRows).
  return (
    <div
      role="group"
      className={styles.sessionLinks}
      aria-label={intl.formatMessage({ id: 'admin.libraries.inUseSessions' }, { name })}
    >
      {blocking.map((session) => (
        <Link key={session.id} variant="inline" href={`/playback/${session.id}`}>
          {intl.formatMessage({ id: 'admin.libraries.inUseSession' }, { name: session.originName })}
        </Link>
      ))}
    </div>
  );
}
