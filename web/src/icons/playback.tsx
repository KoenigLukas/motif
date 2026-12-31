import { Icon, type NamedIconProps } from './Icon';

/** Lucide: bluetooth (the Bluetooth source) */
export function BluetoothIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="bluetooth" {...props}>
      <path d="m7 7 10 10-5 5V2l5 5L7 17" />
    </Icon>
  );
}

/** Lucide: circle-dashed (starting member: dashed outline, not yet playing) */
export function CircleDashedIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="circle-dashed" {...props}>
      <path d="M10.1 2.182a10 10 0 0 1 3.8 0" />
      <path d="M13.9 21.818a10 10 0 0 1-3.8 0" />
      <path d="M17.609 3.721a10 10 0 0 1 2.69 2.7" />
      <path d="M2.182 13.9a10 10 0 0 1 0-3.8" />
      <path d="M20.279 17.609a10 10 0 0 1-2.7 2.69" />
      <path d="M21.818 10.1a10 10 0 0 1 0 3.8" />
      <path d="M3.721 6.391a10 10 0 0 1 2.7-2.69" />
      <path d="M6.391 20.279a10 10 0 0 1-2.69-2.7" />
    </Icon>
  );
}

/** Lucide: square-dashed (stopping member: dashed square) */
export function SquareDashedIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="square-dashed" {...props}>
      <path d="M5 3a2 2 0 0 0-2 2" />
      <path d="M19 3a2 2 0 0 1 2 2" />
      <path d="M21 19a2 2 0 0 1-2 2" />
      <path d="M5 21a2 2 0 0 1-2-2" />
      <path d="M9 3h1" />
      <path d="M9 21h1" />
      <path d="M14 3h1" />
      <path d="M14 21h1" />
      <path d="M3 9v1" />
      <path d="M21 9v1" />
      <path d="M3 14v1" />
      <path d="M21 14v1" />
    </Icon>
  );
}

/** Lucide: circle-help (stop not confirmed, unknown status) */
export function CircleHelpIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="circle-help" {...props}>
      <circle cx="12" cy="12" r="10" />
      <path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3" />
      <path d="M12 17h.01" />
    </Icon>
  );
}

/** Lucide: shuffle */
export function ShuffleIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="shuffle" {...props}>
      <path d="m18 14 4 4-4 4" />
      <path d="m18 2 4 4-4 4" />
      <path d="M2 18h1.973a4 4 0 0 0 3.3-1.7l5.454-8.6a4 4 0 0 1 3.3-1.7H22" />
      <path d="M2 6h1.972a4 4 0 0 1 3.6 2.2" />
      <path d="M22 18h-6.041a4 4 0 0 1-3.3-1.8l-.359-.45" />
    </Icon>
  );
}

/** Lucide: skip-back (previous file) */
export function SkipBackIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="skip-back" {...props}>
      <polygon points="19 20 9 12 19 4 19 20" />
      <line x1="5" x2="5" y1="19" y2="5" />
    </Icon>
  );
}

/** Lucide: skip-forward (next file) */
export function SkipForwardIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="skip-forward" {...props}>
      <polygon points="5 4 15 12 5 20 5 4" />
      <line x1="19" x2="19" y1="5" y2="19" />
    </Icon>
  );
}

/** Lucide: repeat (repeat all) */
export function RepeatIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="repeat" {...props}>
      <path d="m17 2 4 4-4 4" />
      <path d="M3 11v-1a4 4 0 0 1 4-4h14" />
      <path d="m7 22-4-4 4-4" />
      <path d="M21 13v1a4 4 0 0 1-4 4H3" />
    </Icon>
  );
}

/** Lucide: repeat-1 (repeat one) */
export function Repeat1Icon(props: NamedIconProps) {
  return (
    <Icon data-icon="repeat-1" {...props}>
      <path d="m17 2 4 4-4 4" />
      <path d="M3 11v-1a4 4 0 0 1 4-4h14" />
      <path d="m7 22-4-4 4-4" />
      <path d="M21 13v1a4 4 0 0 1-4 4H3" />
      <path d="M11 10h1v4" />
    </Icon>
  );
}

/** Lucide: volume-2 (the volume of a whole playback) */
export function VolumeIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="volume-2" {...props}>
      <path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z" />
      <path d="M16 9a5 5 0 0 1 0 6" />
      <path d="M19.364 18.364a9 9 0 0 0 0-12.728" />
    </Icon>
  );
}

/** Lucide: moon (the sleep timer) */
export function MoonIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="moon" {...props}>
      <path d="M20.985 12.486a9 9 0 1 1-9.473-9.472c.405-.022.617.46.402.803a6 6 0 0 0 8.268 8.268c.344-.215.825-.004.803.401" />
    </Icon>
  );
}
