import { useEffect, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, serverNow, type PlaybackSession } from '../../../api';
import { RowMenu, useErrorToast } from '../../../components';
import { MoonIcon } from '../../../icons/playback';
import { useSession } from '../../../session/SessionContext';
import styles from './SleepKey.module.css';

const CHOICES = [15, 30, 45, 60, 90] as const;
const LOOK_MS = 5000;

/** The whole minutes until the playback ends by itself, the running one included; null without a sleep timer. */
function useMinutesLeft(sleepAt: string | undefined): number | null {
  const [now, setNow] = useState(() => serverNow());
  useEffect(() => {
    if (sleepAt === undefined) return undefined;
    const look = () => setNow(serverNow());
    const first = window.setTimeout(look, 0);
    const timer = window.setInterval(look, LOOK_MS);
    return () => {
      window.clearTimeout(first);
      window.clearInterval(timer);
    };
  }, [sleepAt]);
  return sleepAt === undefined ? null : Math.max(1, Math.ceil((Date.parse(sleepAt) - now) / 60_000));
}

/** The sleep timer of a playback: a moon, with the minutes that are left. */
export function SleepKey({ session, setSession }: { readonly session: PlaybackSession; readonly setSession: (session: PlaybackSession) => void }) {
  const intl = useIntl();
  const { api } = useSession();
  const failed = useErrorToast();
  const left = useMinutesLeft(session.sleepAt);
  const set = (minutes: number | null) => {
    if (!api) return;
    void callApi(() => api.client.PUT('/playback/sessions/{sessionId}/sleep', { params: { path: { sessionId: session.id } }, body: { minutes } })).then((result) => {
      if (result.ok) setSession(result.data);
      else failed(result.error);
    });
  };
  return (
    <div className={styles.sleep} data-on={left !== null || undefined}>
      <RowMenu
        label={left === null ? intl.formatMessage({ id: 'playback.sleep' }) : intl.formatMessage({ id: 'playback.sleep.left' }, { minutes: left })}
        icon={
          <span className={styles.key}>
            <MoonIcon size="md" />
            {left === null ? null : <span>{intl.formatMessage({ id: 'playback.sleep.minutes' }, { minutes: left })}</span>}
          </span>
        }
        items={[
          ...CHOICES.map((minutes) => ({ id: String(minutes), label: intl.formatMessage({ id: 'playback.sleep.in' }, { minutes }) })),
          ...(left === null ? [] : [{ id: 'off', label: intl.formatMessage({ id: 'playback.sleep.off' }), separatorBefore: true }]),
        ]}
        onAction={(id) => set(id === 'off' ? null : Number(id))}
      />
    </div>
  );
}
