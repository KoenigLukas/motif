import { useIntl } from 'react-intl';
import { SectionPane, Segments, SettingRow, SettingRows, Switch } from '../../components';
import { useLocaleSetting, type Locale, type MessageId } from '../../i18n';
import { useAppearance } from '../../theme/appearance';
import { setColorScheme, useColorChoice, type ColorChoice } from '../../theme/colorScheme';

/**
 * The look of this browser (restyle-map V7, V8, V11): System, Light or Dark (FEAT-027), the interface
 * language (D-165, ADR 0056; each language is named in itself, and it follows the browser language until
 * it is chosen here) and the two switches for less transparency and less motion. All of it is stored per browser.
 */
export function AppearanceCard() {
  const intl = useIntl();
  const { settings, set } = useAppearance();
  const colorChoice = useColorChoice();
  const { locale, setLocale } = useLocaleSetting();
  const text = (id: MessageId) => intl.formatMessage({ id });
  return (
    <SectionPane title={text('profile.appearance.title')}>
      <SettingRows label={text('profile.appearance.title')}>
        <SettingRow
          title={text('profile.appearance.theme')}
          end={
            <Segments<ColorChoice>
              label={text('profile.appearance.theme')}
              value={colorChoice}
              options={[
                { value: 'system', label: text('profile.appearance.themeSystem') },
                { value: 'light', label: text('profile.appearance.themeLight') },
                { value: 'dark', label: text('profile.appearance.themeDark') },
              ]}
              onChange={setColorScheme}
            />
          }
        />
        <SettingRow
          title={text('profile.appearance.language')}
          note={text('profile.appearance.languageBody')}
          end={
            <Segments<Locale>
              label={text('profile.appearance.language')}
              value={locale}
              options={[
                { value: 'en', label: <span lang="en">{text('profile.appearance.languageEnglish')}</span> },
                { value: 'de', label: <span lang="de">{text('profile.appearance.languageGerman')}</span> },
              ]}
              onChange={setLocale}
            />
          }
        />
        <SettingRow
          title={text('profile.appearance.reduceTransparency')}
          end={
            <Switch
              hideLabel
              label={text('profile.appearance.reduceTransparency')}
              isSelected={settings.transparency}
              onChange={(on) => set('transparency', on)}
            />
          }
        />
        <SettingRow
          title={text('profile.appearance.reduceMotion')}
          end={
            <Switch
              hideLabel
              label={text('profile.appearance.reduceMotion')}
              isSelected={settings.motion}
              onChange={(on) => set('motion', on)}
            />
          }
        />
      </SettingRows>
    </SectionPane>
  );
}
