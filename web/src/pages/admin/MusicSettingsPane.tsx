import { useRef } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MusicSettings, noClient } from '../../api';
import { SectionPane, SettingRow, SettingRows, Switch, useErrorToast } from '../../components';
import { useSession } from '../../session/SessionContext';
import { useAdminResource } from './adminShared';

const SETTINGS = [
  { key: 'onlineLyrics', name: 'admin.libraries.onlineLyrics', note: 'admin.libraries.onlineLyricsNote' },
] as const;

/** What holds for the music of the whole house: words from LRCLIB (ADR 0188). */
export function MusicSettingsPane() {
  const { api } = useSession();
  const intl = useIntl();
  const failed = useErrorToast();
  const { data, setData } = useAdminResource<MusicSettings>(async (signal) => (api ? callApi(() => api.client.GET('/music/settings', { signal })) : noClient()));
  /** One change at a time, in the order of the presses. */
  const before = useRef<Promise<unknown>>(Promise.resolve());
  /** What the switches show now, with the changes that are still on their way. */
  const shown = useRef<MusicSettings | null>(null);
  if (!api || !data) {
    return null;
  }

  const show = (change: Partial<MusicSettings>) => {
    shown.current = { ...(shown.current ?? data), ...change };
    setData(shown.current);
  };
  const change = (key: keyof MusicSettings, isOn: boolean) => {
    show({ [key]: isOn });
    before.current = before.current.then(async () => {
      // Only what was pressed: the other settings may have changed elsewhere.
      const result = await callApi(() => api.client.PUT('/music/settings', { body: { [key]: isOn } }));
      if (!result.ok) {
        show({ [key]: !isOn });
        failed(result.error);
      }
    });
  };

  return (
    <SectionPane aria-label={intl.formatMessage({ id: 'admin.libraries.playing' })}>
      <SettingRows label={intl.formatMessage({ id: 'admin.libraries.playing' })}>
        {SETTINGS.map(({ key, name, note }) => (
          <SettingRow
            key={key}
            title={intl.formatMessage({ id: name })}
            note={intl.formatMessage({ id: note })}
            end={<Switch label={intl.formatMessage({ id: name })} hideLabel isSelected={data[key]} onChange={(isOn) => change(key, isOn)} />}
          />
        ))}
      </SettingRows>
    </SectionPane>
  );
}
