import type { ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { MessageId } from '../i18n';
import {
  AlertWarningIcon,
  CircleDashedIcon,
  CircleHelpIcon,
  OfflineIcon,
  RefreshIcon,
  SquareDashedIcon,
} from '../icons';
import { LevelMeter } from './LevelMeter';
import { StatusChip, type StatusChipSize, type StatusChipTone } from './StatusChip';
import type { MemberStatus } from '../api';


interface StatusEntry {
  label: MessageId;
  /** The fill of the status (rule R1); none for an outlined status. */
  tone?: StatusChipTone;
  icon: ReactNode;
  /** Transport model, ADR 0004 Proposed: wording may change. One table, so a changed contract replaces it. */
  provisional: boolean;
  note?: MessageId;
}

const STATUS_TABLE: Record<MemberStatus, StatusEntry> = {
  starting: {
    label: 'components.memberStatus.starting',
    tone: 'info',
    icon: <CircleDashedIcon size="sm" />,
    provisional: false,
  },
  playing: {
    label: 'components.memberStatus.playing',
    tone: 'playing',
    icon: <LevelMeter />,
    provisional: false,
  },
  offline: {
    label: 'common.status.offline',
    icon: <OfflineIcon size="sm" />,
    provisional: false,
    note: 'components.memberStatus.offlineNote',
  },
  recovering: {
    label: 'components.memberStatus.recovering',
    tone: 'warning',
    icon: <RefreshIcon size="sm" />,
    provisional: true,
    note: 'components.memberStatus.recoveringNote',
  },
  output_fault: {
    label: 'components.memberStatus.outputFault',
    tone: 'danger',
    icon: <AlertWarningIcon size="sm" />,
    provisional: true,
    note: 'components.memberStatus.outputFaultNote',
  },
  stopping: {
    label: 'components.memberStatus.stopping',
    tone: 'neutral',
    icon: <SquareDashedIcon size="sm" />,
    provisional: true,
  },
  stop_unconfirmed: {
    label: 'components.memberStatus.stopUnconfirmed',
    tone: 'danger',
    icon: <CircleHelpIcon size="sm" />,
    provisional: true,
    note: 'components.memberStatus.stopUnconfirmedNote',
  },
};

const UNKNOWN_ENTRY: StatusEntry = {
  label: 'common.state.unknown',
  tone: 'neutral',
  icon: <CircleHelpIcon size="sm" />,
  provisional: false,
};

function entryFor(status: string): StatusEntry {
  return Object.hasOwn(STATUS_TABLE, status) ? STATUS_TABLE[status as MemberStatus] : UNKNOWN_ENTRY;
}

/** The label of a member status; an unknown status (a newer contract) reads "Unknown". */
export function memberStatusLabel(intl: IntlShape, status: string): string {
  return intl.formatMessage({ id: entryFor(status).label });
}

/** The member's own line for a status that needs one (PB-11), or undefined. */
export function memberStatusNote(
  intl: IntlShape,
  status: string,
  name: string,
): string | undefined {
  const id = entryFor(status).note;
  return id ? intl.formatMessage({ id }, { name }) : undefined;
}

/** True for the transport-related statuses that stay provisional until ADR 0004 is accepted. */
export function isProvisionalMemberStatus(status: string): boolean {
  return entryFor(status).provisional;
}

export interface MemberStatusBadgeProps {
  /** Status as returned by the server; any string is accepted. */
  status: string;
  size?: StatusChipSize;
  className?: string;
}

/** Member status badge: icon and text, never colour alone. Not a live region (N1). */
export function MemberStatusBadge({ status, size, className }: MemberStatusBadgeProps) {
  const intl = useIntl();
  const entry = entryFor(status);
  return (
    <StatusChip
      icon={entry.icon}
      label={intl.formatMessage({ id: entry.label })}
      tone={entry.tone}
      size={size}
      look="signal"
      lamp={status === 'offline' ? 'off' : undefined}
      quiet={status === 'playing'}
      className={className}
      data-status={status}
      data-provisional={entry.provisional ? 'true' : undefined}
    />
  );
}
