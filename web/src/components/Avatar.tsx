import type { CSSProperties, ReactNode } from 'react';
import { EntityIcon } from './EntityIcon';
import { AVATAR_ART } from './avatarArt';
import { joinClasses } from './classNames';
import styles from './Avatar.module.css';

/**
 * The artwork of a built-in avatar key served by listAvatars (the server key is the only identity). An
 * unknown key, of a newer server or of the set before FEAT-083, renders the generic user mark (the entity
 * icon of a user), never the initials, which are reserved for "no avatar" (null).
 */
function artOf(avatarKey: string | null | undefined) {
  const key = avatarKey?.toLowerCase();
  return key && Object.hasOwn(AVATAR_ART, key) ? AVATAR_ART[key] : undefined;
}

/** True when the key has built-in artwork. */
export function hasAvatarIcon(avatarKey: string | null | undefined): boolean {
  return artOf(avatarKey) !== undefined;
}

/** Initials fallback: the first letter of the name, upper case. */
export function avatarInitials(name: string): string {
  const first = Array.from(name.trim())[0];
  return first ? first.toLocaleUpperCase() : '';
}

export interface AvatarProps {
  /** Built-in avatar key from the API, or null for "no avatar" (initials). */
  avatarKey: string | null | undefined;
  /** User name, used for the initials fallback. */
  name: string;
  size?: 'md' | 'lg';
  className?: string;
  /**
   * Accessible name (usually the user's name). Give it when the name is not shown as text
   * next to the avatar; the avatar is then an image. Without it the avatar is decorative.
   */
  label?: string;
}

export function Avatar({ avatarKey, name, size = 'md', className, label }: AvatarProps) {
  const art = artOf(avatarKey);
  const initials = avatarInitials(name);

  let content: ReactNode;
  if (art) {
    content = (
      <svg viewBox="0 0 64 64" aria-hidden="true" className={styles.art} style={{ '--face-hue': art.hue } as CSSProperties}>
        <rect className={styles.ground} width="64" height="64" />
        {art.drawing}
      </svg>
    );
  } else if (avatarKey) {
    content = <EntityIcon kind="user" />;
  } else {
    content = initials ? initials : <EntityIcon kind="user" />;
  }

  return (
    <span
      {...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true })}
      data-avatar-key={avatarKey ?? ''}
      className={joinClasses(styles.avatar, size === 'lg' && styles.lg, className)}
    >
      {content}
    </span>
  );
}
