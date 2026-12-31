import { useIntl } from 'react-intl';
import { SegmentLinks } from '../../components';

/** The two views of the system: how it is doing, and what its parts wrote. */
export function MonitoringTabs({ current }: { readonly current: 'overview' | 'logs' }) {
  const intl = useIntl();
  return (
    <SegmentLinks
      label={intl.formatMessage({ id: 'admin.monitoring.title' })}
      items={[
        { href: '/admin/monitoring', label: intl.formatMessage({ id: 'admin.monitoring.tab.overview' }), isCurrent: current === 'overview' },
        { href: '/admin/monitoring/logs', label: intl.formatMessage({ id: 'admin.logs.title' }), isCurrent: current === 'logs' },
      ]}
    />
  );
}
