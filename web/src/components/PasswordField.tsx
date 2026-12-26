import { forwardRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { EyeIcon, EyeOffIcon } from '../icons';
import { IconButton } from './IconButton';
import { TextField, type TextFieldProps } from './TextField';

export interface PasswordFieldProps
  extends Omit<TextFieldProps, 'type' | 'inputAddon' | 'footer'> {
  /**
   * Accessible name of the toggle. It stays fixed; only aria-pressed changes (CD1.6).
   * Defaults to "Show password"; a second field may use "Show confirm password".
   */
  toggleLabel?: string;
  /** Value this field must repeat (the "repeat password" field). */
  mustMatch?: string;
  /** Error text for a mismatch. */
  mismatchMessage?: string;
  /** Show the mismatch error right away. Otherwise it shows after the field loses focus once. */
  showMismatch?: boolean;
}

export const PasswordField = forwardRef<HTMLInputElement, PasswordFieldProps>(
  function PasswordField(
    {
      toggleLabel,
      mustMatch,
      mismatchMessage,
      showMismatch = false,
      error,
      value,
      defaultValue,
      onChange,
      onBlur,
      'aria-describedby': describedBy,
      className,
      ...rest
    },
    ref,
  ) {
    const intl = useIntl();
    const [visible, setVisible] = useState(false);
    const [inner, setInner] = useState(defaultValue ?? '');
    const [touched, setTouched] = useState(false);
    const current = value ?? inner;

    const mismatch =
      mustMatch !== undefined &&
      current !== '' &&
      current !== mustMatch &&
      (touched || showMismatch);
    const shownError = error ?? (mismatch
      ? (mismatchMessage ?? intl.formatMessage({ id: 'components.passwordField.mismatch' }))
      : undefined);

    return (
      <TextField
        {...rest}
        ref={ref}
        type={visible ? 'text' : 'password'}
        autoCapitalize="off"
        spellCheck="false"
        value={value}
        defaultValue={defaultValue}
        onChange={(next) => {
          setInner(next);
          onChange?.(next);
        }}
        onBlur={(event) => {
          setTouched(true);
          onBlur?.(event);
        }}
        error={shownError}
        aria-describedby={describedBy}
        className={className}
        inputAddon={
          <IconButton
            variant="secondary"
            aria-label={toggleLabel ?? intl.formatMessage({ id: 'components.passwordField.show' })}
            aria-pressed={visible}
            tooltip=""
            onPress={() => setVisible((previous) => !previous)}
          >
            {visible ? <EyeOffIcon /> : <EyeIcon />}
          </IconButton>
        }
      />
    );
  },
);
