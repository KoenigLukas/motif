import { useId, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import { PasswordField } from '../../components';
import { PasswordChecks } from './PasswordChecks';

export interface NewPasswordFieldsProps {
  /** Signup labels the pair "Password"; the recovery pages "New password". */
  readonly kind: 'signup' | 'recovery';
  readonly passwordRef: RefObject<HTMLInputElement | null>;
  readonly confirmRef: RefObject<HTMLInputElement | null>;
  readonly password: string;
  readonly confirm: string;
  readonly onPasswordChange: (value: string) => void;
  readonly onConfirmChange: (value: string) => void;
  readonly onPasswordBlur: () => void;
  readonly onConfirmBlur: () => void;
  readonly passwordError?: string;
  readonly confirmError?: string;
}

/**
 * The new password with its rules and the confirmation, as signup, /recover and /recover/link
 * show them (FR-APP-010, FR-AUTH-010). Length checks count code points (accountRules).
 */
export function NewPasswordFields({
  kind,
  passwordRef,
  confirmRef,
  password,
  confirm,
  onPasswordChange,
  onConfirmChange,
  onPasswordBlur,
  onConfirmBlur,
  passwordError,
  confirmError,
}: NewPasswordFieldsProps) {
  const intl = useIntl();
  const checksId = useId();
  const recovery = kind === 'recovery';
  return (
    <>
      <PasswordField
        ref={passwordRef}
        label={intl.formatMessage({ id: recovery ? 'account.field.newPassword' : 'account.field.password' })}
        name={recovery ? 'newPassword' : 'password'}
        isRequired
        toggleLabel={recovery ? intl.formatMessage({ id: 'account.toggle.showNewPassword' }) : undefined}
        aria-describedby={checksId}
        autoComplete="new-password"
        value={password}
        onChange={onPasswordChange}
        onBlur={onPasswordBlur}
        error={passwordError}
      />
      <PasswordChecks id={checksId} value={password} />
      <PasswordField
        ref={confirmRef}
        label={intl.formatMessage({
          id: recovery ? 'account.field.confirmNewPassword' : 'account.field.confirmPassword',
        })}
        name="confirmPassword"
        isRequired
        toggleLabel={intl.formatMessage({
          id: recovery ? 'account.toggle.showConfirmNewPassword' : 'account.toggle.showConfirmPassword',
        })}
        autoComplete="new-password"
        value={confirm}
        onChange={onConfirmChange}
        onBlur={onConfirmBlur}
        error={confirmError}
      />
    </>
  );
}
