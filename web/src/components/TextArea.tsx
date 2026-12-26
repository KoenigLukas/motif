import { forwardRef } from 'react';
import {
  FieldError,
  Label,
  Text,
  TextArea as RacTextArea,
  TextField as RacTextField,
  type TextFieldProps as RacTextFieldProps,
} from 'react-aria-components';
import { AlertErrorIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './TextArea.module.css';

export interface TextAreaProps
  extends Omit<RacTextFieldProps, 'className' | 'children' | 'isInvalid' | 'validate'> {
  /** Visible label. Never a placeholder. */
  label: string;
  /** Help text or a character counter such as "12 of 500", linked with aria-describedby. */
  help?: string;
  /** Field error text. When set the field is invalid and the text is linked with aria-describedby. */
  error?: string;
  rows?: number;
  className?: string;
}

/** Multi-line text field with a visible label, optional help text and a linked error. */
export const TextArea = forwardRef<HTMLTextAreaElement, TextAreaProps>(function TextArea(
  { label, help, error, rows = 3, className, ...rest },
  ref,
) {
  return (
    <RacTextField
      {...rest}
      isInvalid={Boolean(error)}
      validationBehavior="aria"
      className={joinClasses(styles.field, className)}
    >
      <Label className={styles.label}>{label}</Label>
      <RacTextArea ref={ref} className={styles.input} rows={rows} />
      {help ? (
        <Text slot="description" className={styles.help}>
          {help}
        </Text>
      ) : null}
      <FieldError className={styles.error}>
        <AlertErrorIcon size="sm" className={styles.errorIcon} />
        <span>{error}</span>
      </FieldError>
    </RacTextField>
  );
});
