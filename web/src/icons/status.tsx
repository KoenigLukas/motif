import { Icon, type NamedIconProps } from './Icon';

/** Lucide: circle (filled for distinct status shape per accessibility.md A20) */
export function OnlineIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="online" {...props}>
      <circle cx="12" cy="12" r="7" fill="currentColor" />
    </Icon>
  );
}

/** Lucide: ban (struck circle for offline status per accessibility.md A20) */
export function OfflineIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="offline" {...props}>
      <circle cx="12" cy="12" r="10" />
      <path d="m4.9 4.9 14.2 14.2" />
    </Icon>
  );
}

/** Lucide: play (filled triangle for playing status per accessibility.md A20) */
export function PlayingIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="playing" {...props}>
      <polygon points="6 3 20 12 6 21 6 3" fill="currentColor" />
    </Icon>
  );
}

/** Lucide: lock (padlock for in-use status per accessibility.md A20) */
export function InUseIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="in-use" {...props}>
      <rect width="18" height="11" x="3" y="11" rx="2" ry="2" />
      <path d="M7 11V7a5 5 0 0 1 10 0v4" />
    </Icon>
  );
}

/** Lucide: clock (distinct shape for pending adoption status per accessibility.md A20) */
export function ClockIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="clock" {...props}>
      <circle cx="12" cy="12" r="10" />
      <polyline points="12 6 12 12 16 14" />
    </Icon>
  );
}

/** Lucide: timer-off (struck timer for the expired state, distinct from the pending clock; FEAT-105) */
export function TimerOffIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="timer-off" {...props}>
      <path d="M10 2h4" />
      <path d="M4.6 11a8 8 0 0 0 1.7 8.7 8 8 0 0 0 8.7 1.7" />
      <path d="M7.4 7.4a8 8 0 0 1 10.3 1 8 8 0 0 1 .9 10.2" />
      <path d="m2 2 20 20" />
      <path d="M12 12v-2" />
    </Icon>
  );
}

/** Lucide: circle-x */
export function AlertErrorIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="alert-error" {...props}>
      <circle cx="12" cy="12" r="10" />
      <path d="m15 9-6 6" />
      <path d="m9 9 6 6" />
    </Icon>
  );
}

/** Lucide: triangle-alert */
export function AlertWarningIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="alert-warning" {...props}>
      <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3" />
      <path d="M12 9v4" />
      <path d="M12 17h.01" />
    </Icon>
  );
}

/** Lucide: info */
export function AlertInfoIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="alert-info" {...props}>
      <circle cx="12" cy="12" r="10" />
      <path d="M12 16v-4" />
      <path d="M12 8h.01" />
    </Icon>
  );
}

/** Lucide: circle-check */
export function AlertSuccessIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="alert-success" {...props}>
      <circle cx="12" cy="12" r="10" />
      <path d="m9 12 2 2 4-4" />
    </Icon>
  );
}
