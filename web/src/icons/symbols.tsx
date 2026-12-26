import { Icon, type NamedIconProps } from './Icon';

// The symbols a room or speaker group may wear (ADR 0118); EntityIcon maps each EntitySymbol key to one.

/** Lucide: sofa */
export function SofaIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="sofa" {...props}>
      <path d="M20 9V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v3" />
      <path d="M2 16a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-5a2 2 0 0 0-4 0v1.5a.5.5 0 0 1-.5.5h-11a.5.5 0 0 1-.5-.5V11a2 2 0 0 0-4 0z" />
      <path d="M4 18v2" />
      <path d="M20 18v2" />
      <path d="M12 4v9" />
    </Icon>
  );
}

/** Lucide: bed-double */
export function BedIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="bed" {...props}>
      <path d="M2 20v-8a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v8" />
      <path d="M4 10V6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v4" />
      <path d="M12 4v6" />
      <path d="M2 18h20" />
    </Icon>
  );
}

/** Lucide: cooking-pot */
export function CookingPotIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="cooking-pot" {...props}>
      <path d="M2 12h20" />
      <path d="M20 12v8a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-8" />
      <path d="m4 8 16-4" />
      <path d="m8.86 6.78-.45-1.81a2 2 0 0 1 1.45-2.43l1.94-.48a2 2 0 0 1 2.43 1.46l.45 1.8" />
    </Icon>
  );
}

/** Lucide: utensils */
export function DiningIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="dining" {...props}>
      <path d="M3 2v7c0 1.1.9 2 2 2h4a2 2 0 0 0 2-2V2" />
      <path d="M7 2v20" />
      <path d="M21 15V2a5 5 0 0 0-5 5v6c0 1.1.9 2 2 2zm0 0v7" />
    </Icon>
  );
}

/** Lucide: bath */
export function BathIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="bath" {...props}>
      <path d="M10 4 8 6" />
      <path d="M17 19v2" />
      <path d="M2 12h20" />
      <path d="M7 19v2" />
      <path d="M9 5 7.621 3.621A2.121 2.121 0 0 0 4 5v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5" />
    </Icon>
  );
}

/** Lucide: lamp-desk */
export function DeskIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="desk" {...props}>
      <path d="M10.293 2.293a1 1 0 0 1 1.414 0l2.5 2.5 5.994 1.227a1 1 0 0 1 .506 1.687l-7 7a1 1 0 0 1-1.687-.506l-1.227-5.994-2.5-2.5a1 1 0 0 1 0-1.414z" />
      <path d="m14.207 4.793-3.414 3.414" />
      <path d="M3 20a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v1a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z" />
      <path d="m9.086 6.5-4.793 4.793a1 1 0 0 0-.18 1.17L7 18" />
    </Icon>
  );
}

/** Lucide: sprout */
export function PlantIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="plant" {...props}>
      <path d="M14 9.536V7a4 4 0 0 1 4-4h1.5a.5.5 0 0 1 .5.5V5a4 4 0 0 1-4 4 4 4 0 0 0-4 4c0 2 1 3 1 5a5 5 0 0 1-1 3" />
      <path d="M4 9a5 5 0 0 1 8 4 5 5 0 0 1-8-4" />
      <path d="M5 21h14" />
    </Icon>
  );
}

/** Lucide: sun */
export function SunIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="sun" {...props}>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2" />
      <path d="M12 20v2" />
      <path d="m4.93 4.93 1.41 1.41" />
      <path d="m17.66 17.66 1.41 1.41" />
      <path d="M2 12h2" />
      <path d="M20 12h2" />
      <path d="m6.34 17.66-1.41 1.41" />
      <path d="m19.07 4.93-1.41 1.41" />
    </Icon>
  );
}

/** Drawn for motif in the Lucide style (Lucide has no stairs): steps with an arrow down them */
export function StairsDownIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="stairs-down" {...props}>
      <path d="M3 21h5v-5h5v-5h5V6h3" />
      <path d="M10 5 4 11" />
      <path d="M4 7v4h4" />
    </Icon>
  );
}

/** Drawn for motif in the Lucide style (Lucide has no stairs): steps with an arrow up them */
export function StairsUpIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="stairs-up" {...props}>
      <path d="M3 21h5v-5h5v-5h5V6h3" />
      <path d="M4 11 10 5" />
      <path d="M6 5h4v4" />
    </Icon>
  );
}

/** Lucide: car */
export function CarIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="car" {...props}>
      <path d="M19 17h2c.6 0 1-.4 1-1v-3c0-.9-.7-1.7-1.5-1.9C18.7 10.6 16 10 16 10s-1.3-1.4-2.2-2.3c-.5-.4-1.1-.7-1.8-.7H5c-.6 0-1.1.4-1.4.9l-1.4 2.9A3.7 3.7 0 0 0 2 12v4c0 .6.4 1 1 1h2" />
      <circle cx="7" cy="17" r="2" />
      <path d="M9 17h6" />
      <circle cx="17" cy="17" r="2" />
    </Icon>
  );
}

/** Lucide: wrench */
export function ToolsIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="tools" {...props}>
      <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.106-3.105c.32-.322.863-.22.983.218a6 6 0 0 1-8.259 7.057l-7.91 7.91a1 1 0 0 1-2.999-3l7.91-7.91a6 6 0 0 1 7.057-8.259c.438.12.54.662.219.984z" />
    </Icon>
  );
}

/** Lucide: dumbbell */
export function DumbbellIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="dumbbell" {...props}>
      <path d="M17.596 12.768a2 2 0 1 0 2.829-2.829l-1.768-1.767a2 2 0 0 0 2.828-2.829l-2.828-2.828a2 2 0 0 0-2.829 2.828l-1.767-1.768a2 2 0 1 0-2.829 2.829z" />
      <path d="m2.5 21.5 1.4-1.4" />
      <path d="m20.1 3.9 1.4-1.4" />
      <path d="M5.343 21.485a2 2 0 1 0 2.829-2.828l1.767 1.768a2 2 0 1 0 2.829-2.829l-6.364-6.364a2 2 0 1 0-2.829 2.829l1.768 1.767a2 2 0 0 0-2.828 2.829z" />
      <path d="m9.6 14.4 4.8-4.8" />
    </Icon>
  );
}

/** Lucide: book-open */
export function BookIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="book" {...props}>
      <path d="M12 5v16" />
      <path d="M20.001 19A2 2 0 0 0 22 17V5a2 2 0 0 0-1.999-2L16 3.002A5 5 0 0 0 12 5a5 5 0 0 0-4-2H4a2 2 0 0 0-2 2v12a2 2 0 0 0 1.999 2H8a5 5 0 0 1 4 2 5 5 0 0 1 4-2z" />
    </Icon>
  );
}

/** Lucide: tv */
export function TvIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="tv" {...props}>
      <path d="m17 2-5 5-5-5" />
      <rect width="20" height="15" x="2" y="7" rx="2" />
    </Icon>
  );
}

/** Lucide: gamepad-2 */
export function GamepadIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="gamepad" {...props}>
      <line x1="6" x2="10" y1="11" y2="11" />
      <line x1="8" x2="8" y1="9" y2="13" />
      <line x1="15" x2="15.01" y1="12" y2="12" />
      <line x1="18" x2="18.01" y1="10" y2="10" />
      <path d="M17.32 5H6.68a4 4 0 0 0-3.978 3.59l-.017.152C2.604 9.416 2 14.456 2 16a3 3 0 0 0 3 3c1 0 1.5-.5 2-1l1.414-1.414A2 2 0 0 1 9.828 16h4.344a2 2 0 0 1 1.414.586L17 18c.5.5 1 1 2 1a3 3 0 0 0 3-3c0-1.545-.604-6.584-.685-7.258q-.01-.075-.017-.151A4 4 0 0 0 17.32 5" />
    </Icon>
  );
}

/** Lucide: toy-brick */
export function ToyBrickIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="toy-brick" {...props}>
      <rect width="18" height="12" x="3" y="8" rx="1" />
      <path d="M10 8V5c0-.6-.4-1-1-1H6a1 1 0 0 0-1 1v3" />
      <path d="M19 8V5c0-.6-.4-1-1-1h-3a1 1 0 0 0-1 1v3" />
    </Icon>
  );
}

/** Lucide: washing-machine */
export function WashingMachineIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="washing-machine" {...props}>
      <path d="M3 6h3" />
      <path d="M17 6h.01" />
      <rect width="18" height="20" x="3" y="2" rx="2" />
      <circle cx="12" cy="13" r="5" />
      <path d="M12 18a2.5 2.5 0 0 0 0-5 2.5 2.5 0 0 1 0-5" />
    </Icon>
  );
}

/** Lucide: door-open */
export function DoorIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="door" {...props}>
      <path d="M10 21H2" />
      <path d="M10 3H7a2 2 0 0 0-2 2v16" />
      <path d="M14 12h.01" />
      <path d="M19 21V5a2 2 0 0 0-1.675-1.974l-6.163-1.013A1 1 0 0 0 10 3v18a1 1 0 0 0 1.124.992z" />
      <path d="M22 21h-3" />
    </Icon>
  );
}

/** Lucide: flame */
export function FlameIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="flame" {...props}>
      <path d="M12 3q1 4 4 6.5t3 5.5a1 1 0 0 1-14 0 5 5 0 0 1 1-3 1 1 0 0 0 5 0c0-2-1.5-3-1.5-5q0-2 2.5-4" />
    </Icon>
  );
}

/** Lucide: waves */
export function WavesIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="waves" {...props}>
      <path d="M2 12q2.5 2 5 0t5 0 5 0 5 0" />
      <path d="M2 19q2.5 2 5 0t5 0 5 0 5 0" />
      <path d="M2 5q2.5 2 5 0t5 0 5 0 5 0" />
    </Icon>
  );
}

/** Lucide: coffee */
export function CoffeeIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="coffee" {...props}>
      <path d="M10 2v2" />
      <path d="M14 2v2" />
      <path d="M16 8a1 1 0 0 1 1 1v8a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4V9a1 1 0 0 1 1-1h14a4 4 0 1 1 0 8h-1" />
      <path d="M6 2v2" />
    </Icon>
  );
}

/** Lucide: music */
export function MusicIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="music" {...props}>
      <path d="M21 16V3a1 1 0 0 0-1.28-.96l-10 2.917a1 1 0 0 0-.72.96V19" />
      <circle cx="18" cy="16" r="3" />
      <circle cx="6" cy="19" r="3" />
    </Icon>
  );
}
