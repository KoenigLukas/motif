import { forwardRef, type ReactNode } from 'react';
import {
  FieldError,
  Input,
  Label,
  Text,
  TextField as RacTextField,
  type TextFieldProps as RacTextFieldProps,
} from 'react-aria-components';
import { useIntl } from 'react-intl';
import { AlertErrorIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './TextField.module.css';

export interface TextFieldProps
  extends Omit<RacTextFieldProps, 'className' | 'children' | 'isInvalid' | 'validate'> {
  /** Visible label (A10). Never a placeholder. */
  label: string;
  /** Help text, linked with aria-describedby. */
  help?: string;
  /** Field error text. When set the field is invalid and the text is linked with aria-describedby. */
  error?: string;
  /** Shows "(required)" in text next to the label. Also sets the native required attribute. */
  isRequired?: boolean;
  /** `autoComplete`, `autoCapitalize`, `spellCheck`, `inputMode` etc. pass through from the RAC props. */
  placeholder?: string;
  autoCapitalize?: 'off' | 'none' | 'on' | 'sentences' | 'words' | 'characters';
  className?: string;
  /** Rendered after the input in the same row (used by PasswordField for the toggle). */
  inputAddon?: ReactNode;
  /** Rendered below the error (used by PasswordField for the policy list). */
  footer?: ReactNode;
}

export const TextField = forwardRef<HTMLInputElement, TextFieldProps>(function TextField(
  {
    label,
    help,
    error,
    isRequired,
    placeholder,
    autoCapitalize,
    className,
    inputAddon,
    footer,
    ...rest
  },
  ref,
) {
  const intl = useIntl();
  const isInvalid = Boolean(error);

  return (
    <RacTextField
      {...rest}
      isRequired={isRequired}
      isInvalid={isInvalid}
      validationBehavior="aria"
      className={joinClasses(styles.field, className)}
    >
      <Label className={styles.label}>
        {label}
        {isRequired ? <span className={styles.req}>
            {intl.formatMessage({ id: 'components.textField.required' })}
          </span> : null}
      </Label>
      <div className={styles.inputRow}>
        <Input
          ref={ref}
          className={styles.input}
          placeholder={placeholder}
          autoCapitalize={autoCapitalize}
        />
        {inputAddon}
      </div>
      {help ? (
        <Text slot="description" className={styles.help}>
          {help}
        </Text>
      ) : null}
      <FieldError className={styles.error}>
        <AlertErrorIcon size="sm" className={styles.errorIcon} />
        <span>{error}</span>
      </FieldError>
      {footer}
    </RacTextField>
  );
});
