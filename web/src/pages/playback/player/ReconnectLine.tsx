import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { useServerNow } from '../../../hooks/useTimers';
import { reconnectText } from '../sessionText';
import styles from './PlainPlayer.module.css';

/** What a playback in `reconnect_wait` waits for and how long: the phone (SP-21), or the library of its songs (QU-13). */
export function ReconnectLine({ session }: { readonly session: Pick<PlaybackSession, 'source' | 'sourceDeadlineAt'> }) {
  const intl = useIntl();
  const now = useServerNow(1000, session.sourceDeadlineAt != null);
  return <p className={styles.text}>{reconnectText(intl, session, now)}</p>;
}
