import { Icon, type NamedIconProps } from './Icon';

/** Lucide: log-out */
export function SignOutIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="sign-out" {...props}>
      <path d="m16 17 5-5-5-5" />
      <path d="M21 12H9" />
      <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
    </Icon>
  );
}

/** Lucide: arrow-left */
export function BackIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="back" {...props}>
      <path d="m12 19-7-7 7-7" />
      <path d="M19 12H5" />
    </Icon>
  );
}

/** Lucide: circle-play (right to play: distinct from the filled triangle of the Playing state) */
export function CirclePlayIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="circle-play" {...props}>
      <circle cx="12" cy="12" r="10" />
      <polygon points="10 8 16 12 10 16 10 8" />
    </Icon>
  );
}

/** Lucide: pencil (right to manage) */
export function PencilIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="pencil" {...props}>
      <path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z" />
      <path d="m15 5 4 4" />
    </Icon>
  );
}

/** Lucide: play */
export function PlayIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="play" {...props}>
      <polygon points="6 3 20 12 6 21 6 3" />
    </Icon>
  );
}

/** Lucide: pause */
export function PauseIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="pause" {...props}>
      <rect x="14" y="3" width="5" height="18" rx="1" />
      <rect x="5" y="3" width="5" height="18" rx="1" />
    </Icon>
  );
}

/** Filled, so it reads as the sign of a player and not as an empty box (Lucide square, drawn smaller). */
export function StopIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="stop" {...props}>
      <rect width="13" height="13" x="5.5" y="5.5" rx="2.5" fill="currentColor" />
    </Icon>
  );
}

/** Lucide: x */
export function CloseIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="close" {...props}>
      <path d="M18 6 6 18" />
      <path d="m6 6 12 12" />
    </Icon>
  );
}

/** Lucide: trash-2 (a destructive Delete, beside its danger colour) */
export function TrashIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="trash" {...props}>
      <path d="M3 6h18" />
      <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
      <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
      <line x1="10" x2="10" y1="11" y2="17" />
      <line x1="14" x2="14" y1="11" y2="17" />
    </Icon>
  );
}

/** Lucide: refresh-cw */
export function RefreshIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="refresh" {...props}>
      <path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8" />
      <path d="M21 3v5h-5" />
      <path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16" />
      <path d="M8 16H3v5" />
    </Icon>
  );
}

/** Lucide: search */
export function SearchIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="search" {...props}>
      <circle cx="11" cy="11" r="8" />
      <path d="m21 21-4.3-4.3" />
    </Icon>
  );
}

/** Lucide: eye */
export function EyeIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="eye" {...props}>
      <path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0" />
      <circle cx="12" cy="12" r="3" />
    </Icon>
  );
}

/** Lucide: eye-off */
export function EyeOffIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="eye-off" {...props}>
      <path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49" />
      <path d="M14.084 14.158a3 3 0 0 1-4.242-4.242" />
      <path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143" />
      <path d="m2 2 20 20" />
    </Icon>
  );
}

/** Lucide: chevron-down */
export function ChevronDownIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="chevron-down" {...props}>
      <path d="m6 9 6 6 6-6" />
    </Icon>
  );
}

/** Lucide: loader-circle */
export function LoaderIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="loader" {...props}>
      <path d="M21 12a9 9 0 1 1-6.219-8.56" />
    </Icon>
  );
}

/** Lucide: chevron-right (opens a screen) */
export function ChevronRightIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="chevron-right" {...props}>
      <path d="m9 18 6-6-6-6" />
    </Icon>
  );
}

/** Lucide: minus */
export function MinusIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="minus" size="sm" strokeWidth={2.5} {...props}>
      <path d="M5 12h14" />
    </Icon>
  );
}

/** Lucide: rotate-ccw. Turns what is drawn. */
export function RotateIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="rotate" {...props}>
      <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
      <path d="M3 3v5h5" />
    </Icon>
  );
}

/** Lucide: box. The house as a model. */
export function ModelIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="model" {...props}>
      <path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z" />
      <path d="m3.3 7 8.7 5 8.7-5" />
      <path d="M12 22V12" />
    </Icon>
  );
}
