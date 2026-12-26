import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { Button } from './Button';
import { DialogFoot, DialogHead, DialogSurface } from './DialogSurface';
import { OneTimeSecret, type OneTimeSecretProps } from './OneTimeSecret';

export interface SecretDialogProps extends Pick<OneTimeSecretProps, 'warning' | 'copyLabel'> {
  readonly title: string;
  /** The link or code. It lives in the caller's memory only (S1) and is gone with `onDone`. */
  readonly value: string;
  /** Names the value for screen readers, for example "Invitation link"; the title is the default. */
  readonly label?: string;
  readonly kind?: 'code' | 'link';
  readonly onDone: () => void;
  /** A line below the value, for example until when the link is valid. */
  readonly children?: ReactNode;
}

/**
 * Shows a link or code that is given out once. Only "Done" and the X close it, never Escape or a press beside
 * it, so nobody loses the value by accident. Mount it while there is a value.
 */
export function SecretDialog({ title, value, label, kind = 'link', warning, copyLabel, onDone, children }: SecretDialogProps) {
  const intl = useIntl();
  return (
    <DialogSurface isOpen isDismissable={false} isKeyboardDismissDisabled>
      <DialogHead title={title} onClose={onDone} />
      <OneTimeSecret
        label={label ?? title}
        hideLabel
        value={value}
        kind={kind}
        {...(warning ? { warning } : {})}
        {...(copyLabel ? { copyLabel } : {})}
      />
      {children}
      <DialogFoot>
        <Button variant="primary" onPress={onDone}>
          {intl.formatMessage({ id: 'common.action.done' })}
        </Button>
      </DialogFoot>
    </DialogSurface>
  );
}
