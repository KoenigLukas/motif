import { useIntl } from 'react-intl';
import { SectionPane, SettingRow, SettingRows } from '../../components';
import linkStyles from '../../components/Link.module.css';
import type { MessageId } from '../../i18n';
import { SETUP_PATH, useSetupPage } from '../shared/useSetupPage';

/**
 * "This device" (FEAT-192, ADR 0149): the way to the setup page, on which a device learns to trust motif.
 * The server renders that page itself, so this is a plain link, not a route of the app. Without one there is no card.
 */
export function DeviceCard() {
  const intl = useIntl();
  const hasSetupPage = useSetupPage();
  const text = (id: MessageId) => intl.formatMessage({ id });
  if (!hasSetupPage) {
    return null;
  }
  return (
    <SectionPane title={text('profile.device.title')}>
      <SettingRows label={text('profile.device.title')}>
        <SettingRow
          title={text('profile.device.warning')}
          note={text('profile.device.body')}
          end={
            <a href={SETUP_PATH} className={`${linkStyles.link} ${linkStyles.button}`}>
              {text('profile.device.action')}
            </a>
          }
        />
      </SettingRows>
    </SectionPane>
  );
}
