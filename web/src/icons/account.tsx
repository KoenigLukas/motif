import { Icon, type NamedIconProps } from './Icon';

/** Lucide: copy */
export function CopyIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="copy" {...props}>
      <rect width="14" height="14" x="8" y="8" rx="2" ry="2" />
      <path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />
    </Icon>
  );
}

/** Lucide: user (Standard user role) */
export function UserIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="user" {...props}>
      <path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2" />
      <circle cx="12" cy="7" r="4" />
    </Icon>
  );
}

/** Lucide: user-check (Redeemed invitation) */
export function UserCheckIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="user-check" {...props}>
      <path d="m16 11 2 2 4-4" />
      <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
      <circle cx="9" cy="7" r="4" />
    </Icon>
  );
}

/** Lucide: circle-user (the "You" marker) */
export function CircleUserIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="circle-user" {...props}>
      <circle cx="12" cy="12" r="10" />
      <circle cx="12" cy="10" r="3" />
      <path d="M7 20.662V19a2 2 0 0 1 2-2h6a2 2 0 0 1 2 2v1.662" />
    </Icon>
  );
}

/** Lucide: shield-check (Administrator role) */
export function ShieldCheckIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="shield-check" {...props}>
      <path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z" />
      <path d="m9 12 2 2 4-4" />
    </Icon>
  );
}

/** Lucide: monitor (Current device marker) */
export function MonitorIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="monitor" {...props}>
      <rect width="20" height="14" x="2" y="3" rx="2" />
      <line x1="8" x2="16" y1="21" y2="21" />
      <line x1="12" x2="12" y1="17" y2="21" />
    </Icon>
  );
}

/** Lucide: users (User groups) */
export function UsersIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="users" {...props}>
      <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
      <circle cx="9" cy="7" r="4" />
      <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
      <path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </Icon>
  );
}

/** Lucide: mail (Invitations) */
export function MailIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="mail" {...props}>
      <rect width="20" height="16" x="2" y="4" rx="2" />
      <path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" />
    </Icon>
  );
}

/** Lucide: smartphone, slimmer */
export function PhoneIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="phone" {...props}>
      <rect width="11" height="20" x="6.5" y="2" rx="2" ry="2" />
      <path d="M12 18h.01" />
    </Icon>
  );
}
