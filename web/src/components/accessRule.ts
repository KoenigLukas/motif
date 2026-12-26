/** The two rights of one item. Manage always implies Use (D-014): there is no Manage-only state. */
export interface AccessValue {
  play: boolean;
  manage: boolean;
}

export interface AccessChange {
  value: AccessValue;
  /** True when unchecking "Can play" also cleared "Can manage" (the screen announces it, GE-3). */
  manageCleared: boolean;
}

/** Applies one checkbox change under the rule of GE-3. */
export function changeAccess(
  current: AccessValue,
  right: 'play' | 'manage',
  checked: boolean,
): AccessChange {
  if (right === 'manage') {
    return {
      value: checked ? { play: true, manage: true } : { play: current.play, manage: false },
      manageCleared: false,
    };
  }
  if (checked) {
    return { value: { play: true, manage: current.manage }, manageCleared: false };
  }
  return { value: { play: false, manage: false }, manageCleared: current.manage };
}
