import { useIntl } from 'react-intl';
import { SegmentLinks } from '../../components';

const TABS = ['overview', 'playlists', 'albums', 'artists', 'songs', 'genres', 'folders'] as const;
export type LibraryTab = (typeof TABS)[number] | 'tidy';

const hrefOf = (tab: LibraryTab) => (tab === 'overview' ? '/music' : tab === 'folders' ? '/libraries' : `/music/${tab}`);

/** The views of the Library as one row. The folders are a view of it as well. */
export function LibraryTabs({ current, canTidy = false }: { readonly current: LibraryTab; readonly canTidy?: boolean }) {
  const intl = useIntl();
  const tabs: readonly LibraryTab[] = canTidy ? [...TABS, 'tidy'] : TABS;
  return (
    <SegmentLinks
      label={intl.formatMessage({ id: 'music.tabs' })}
      items={tabs.map((tab) => ({ href: hrefOf(tab), label: intl.formatMessage({ id: `music.tab.${tab}` }), isCurrent: tab === current }))}
    />
  );
}
