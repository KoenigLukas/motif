import { useId } from 'react';
import { useIntl } from 'react-intl';
import {
  Button as RacButton,
  FieldError,
  Label,
  ListBox,
  ListBoxItem,
  Popover,
  Select as RacSelect,
  SelectValue,
  Text,
  type Key,
} from 'react-aria-components';
import { AlertErrorIcon, ChevronDownIcon } from '../icons';
import { joinClasses } from './classNames';
import overlay from './Overlay.module.css';
import styles from './Select.module.css';
import vhStyles from './visuallyHidden.module.css';

export interface SelectOption {
  id: string;
  label: string;
  /** Shown but not choosable (for example a room that is playing). */
  isDisabled?: boolean;
}

export interface SelectProps {
  /** Visible label. Never a placeholder. */
  label: string;
  /** Draws no label where the heading right above says the same words; it stays the accessible name. */
  isLabelHidden?: boolean;
  options: SelectOption[];
  value: string | null;
  onChange: (value: string) => void;
  placeholder?: string;
  /** Disables the control. Give `disabledReason` so the reason is text (SK-13). */
  isDisabled?: boolean;
  /** Reason text shown under a disabled select and linked with aria-describedby. */
  disabledReason?: string;
  help?: string;
  error?: string;
  /** Fits the content instead of filling the row (for the log line count). */
  auto?: boolean;
  className?: string;
}

/**
 * Labelled select. Keyboard (React Aria): Enter, Space or Arrow Down open the list, arrows move, Enter chooses,
 * Esc closes and returns focus to the button, type-ahead jumps to an option.
 */
export function Select({
  label,
  isLabelHidden = false,
  options,
  value,
  onChange,
  placeholder,
  isDisabled = false,
  disabledReason,
  help,
  error,
  auto = false,
  className,
}: SelectProps) {
  const intl = useIntl();
  const reasonId = useId();
  const showReason = isDisabled && Boolean(disabledReason);

  return (
    <RacSelect
      selectedKey={value}
      onSelectionChange={(key: Key | null) => {
        if (key !== null) {
          onChange(String(key));
        }
      }}
      placeholder={placeholder ?? intl.formatMessage({ id: 'components.select.placeholder' })}
      isDisabled={isDisabled}
      isInvalid={Boolean(error)}
      validationBehavior="aria"
      aria-describedby={showReason ? reasonId : undefined}
      className={joinClasses(styles.field, auto && styles.auto, className)}
    >
      <Label className={isLabelHidden ? vhStyles.visuallyHidden : styles.label}>{label}</Label>
      <RacButton className={styles.button}>
        <SelectValue className={styles.value} />
        <ChevronDownIcon size="sm" />
      </RacButton>
      {help ? (
        <Text slot="description" className={styles.help}>
          {help}
        </Text>
      ) : null}
      {showReason ? (
        <p id={reasonId} className={styles.help}>
          {disabledReason}
        </p>
      ) : null}
      <FieldError className={styles.error}>
        <AlertErrorIcon size="sm" className={styles.errorIcon} />
        <span>{error}</span>
      </FieldError>
      <Popover className={joinClasses(overlay.popover, styles.popover)}>
        <ListBox className={styles.listBox}>
          {options.map((option) => (
            <ListBoxItem
              key={option.id}
              id={option.id}
              textValue={option.label}
              isDisabled={option.isDisabled}
              className={styles.option}
            >
              {option.label}
            </ListBoxItem>
          ))}
        </ListBox>
      </Popover>
    </RacSelect>
  );
}
