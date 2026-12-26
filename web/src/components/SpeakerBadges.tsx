import { useIntl } from 'react-intl';
import type { MessageId } from '../i18n';
import { Badge } from './Badge';
import type { StatusChipSize } from './StatusChip';

export type SpeakerConnectionState = 'online' | 'offline' | 'connecting';

const CONNECTION_LABEL: Record<SpeakerConnectionState, MessageId> = {
  online: 'common.status.online',
  offline: 'common.status.offline',
  connecting: 'components.speakerBadge.connecting',
};

interface SpeakerConnectionBadgeProps {
  state: SpeakerConnectionState;
  size?: StatusChipSize;
  className?: string;
  /** False draws the word of a normal state too, where the state is the page's subject (Badge). */
  quiet?: boolean;
}

/** Connection badge: Online, Offline or Connecting. Icon shape plus text, never colour only (A20). */
export function SpeakerConnectionBadge({ state, size, className, quiet }: SpeakerConnectionBadgeProps) {
  const intl = useIntl();
  return <Badge variant={state} label={intl.formatMessage({ id: CONNECTION_LABEL[state] })} size={size} className={className} quiet={quiet} />;
}
