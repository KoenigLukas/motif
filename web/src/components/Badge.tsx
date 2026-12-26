import type { ReactNode } from 'react';
import {
  AlertErrorIcon,
  AlertInfoIcon,
  AlertSuccessIcon,
  AlertWarningIcon,
  CircleHelpIcon,
  CirclePlayIcon,
  CircleUserIcon,
  LoaderIcon,
  MonitorIcon,
  OfflineIcon,
  OnlineIcon,
  PencilIcon,
  ShieldCheckIcon,
  TimerOffIcon,
  UserCheckIcon,
} from '../icons';
import { EntityIcon } from './EntityIcon';
import { joinClasses } from './classNames';
import styles from './Badge.module.css';
import { StatusChip, type StatusChipSize, type StatusChipTone } from './StatusChip';
import vhStyles from './visuallyHidden.module.css';

export type BadgeVariant =
  | 'online'
  | 'connecting'
  | 'offline'
  | 'info'
  | 'warning'
  | 'danger'
  | 'success'
  | 'neutral'
  | 'can-play'
  | 'can-manage'
  | 'valid'
  | 'redeemed'
  | 'expired'
  | 'revoked'
  | 'admin'
  | 'standard'
  | 'you'
  | 'current-device';

/** The variants with a look of their own beyond their tone: an outline colour or a border style. */
const VARIANT_CLASS: Partial<Record<BadgeVariant, string>> = {
  'can-play': styles.canPlay,
  'can-manage': styles.canManage,
  valid: styles.valid,
  redeemed: styles.redeemed,
  expired: styles.expired,
  revoked: styles.revoked,
  admin: styles.admin,
  standard: styles.standard,
  you: styles.you,
  'current-device': styles.currentDevice,
};

/** The statuses with a fill of their own: the same tone as the playback chips (rule R1, FEAT-110). */
const VARIANT_TONE: Partial<Record<BadgeVariant, StatusChipTone>> = {
  neutral: 'neutral',
  connecting: 'info',
  info: 'info',
  warning: 'warning',
  success: 'success',
  danger: 'danger',
};

/** The live states: what a speaker does right now. They are drawn as a signal (ADR 0119). */
const LIVE: ReadonlySet<BadgeVariant> = new Set(['online', 'offline', 'connecting']);

/** The normal live state: the lamp says it, the word is for screen readers. */
const QUIET: ReadonlySet<BadgeVariant> = new Set(['online']);

function renderBadgeIcon(variant: BadgeVariant): ReactNode {
  switch (variant) {
    case 'online':
      return <OnlineIcon size="sm" />;
    case 'offline':
      return <OfflineIcon size="sm" />;
    case 'connecting':
      return <LoaderIcon size="sm" />;
    case 'success':
    case 'valid':
      return <AlertSuccessIcon size="sm" />;
    case 'danger':
    case 'revoked':
      return <AlertErrorIcon size="sm" />;
    case 'redeemed':
      return <UserCheckIcon size="sm" />;
    case 'expired':
      return <TimerOffIcon size="sm" />;
    case 'admin':
      return <ShieldCheckIcon size="sm" />;
    case 'standard':
      return <EntityIcon kind="user" size="sm" />;
    case 'you':
      return <CircleUserIcon size="sm" />;
    case 'current-device':
      return <MonitorIcon size="sm" />;
    case 'warning':
      return <AlertWarningIcon size="sm" />;
    case 'can-play':
      return <CirclePlayIcon size="sm" />;
    case 'can-manage':
      return <PencilIcon size="sm" />;
    case 'neutral':
      return <CircleHelpIcon size="sm" />;
    case 'info':
      return <AlertInfoIcon size="sm" />;
  }
}

export interface BadgeProps {
  variant: BadgeVariant;
  label: string;
  size?: StatusChipSize;
  className?: string;
  /** Draws the lamp without its word; Online does so by default, since only an exception needs words (ADR 0119). */
  quiet?: boolean;
}

/** A status or role badge, drawn as the one status chip (rule R1, FEAT-110). */
export function Badge({ variant, label, size, className, quiet = QUIET.has(variant) }: BadgeProps) {
  return (
    <StatusChip
      icon={renderBadgeIcon(variant)}
      label={label}
      tone={VARIANT_TONE[variant]}
      size={size}
      look={LIVE.has(variant) ? 'signal' : 'label'}
      lamp={variant === 'online' ? 'on' : variant === 'offline' ? 'off' : undefined}
      quiet={quiet}
      className={joinClasses(VARIANT_CLASS[variant], className)}
    />
  );
}

export interface CountBadgeProps {
  count: number;
  srLabel: string;
  className?: string;
}

export function CountBadge({ count, srLabel, className }: CountBadgeProps) {
  if (count <= 0) {
    return null;
  }

  return (
    <>
      <span aria-hidden="true" className={joinClasses(styles.count, className)}>
        {count}
      </span>
      <span className={vhStyles.visuallyHidden}>{`, ${count} ${srLabel}`}</span>
    </>
  );
}
