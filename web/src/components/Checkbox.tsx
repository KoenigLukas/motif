import type { ReactNode } from 'react';
import {
  Checkbox as RacCheckbox,
  CheckboxGroup as RacCheckboxGroup,
  Label,
  Text,
  type CheckboxGroupProps as RacCheckboxGroupProps,
  type CheckboxProps as RacCheckboxProps,
} from 'react-aria-components';
import { joinClasses } from './classNames';
import styles from './Checkbox.module.css';

export interface CheckboxProps extends Omit<RacCheckboxProps, 'className' | 'children'> {
  /** Label content; may hold secondary text. Omit and pass `aria-label` for a box with no visible label. */
  children?: ReactNode;
  className?: string;
}

/** Checkbox with a drawn box: the checked state is a mark and a thicker border, not colour alone. */
export function Checkbox({ children, className, ...rest }: CheckboxProps) {
  return (
    <RacCheckbox {...rest} className={joinClasses(styles.check, className)}>
      {({ isSelected }) => (
        <>
          <span className={styles.box} aria-hidden="true">
            {isSelected ? '✓' : ''}
          </span>
          {children ? <span className={styles.content}>{children}</span> : null}
        </>
      )}
    </RacCheckbox>
  );
}

export interface CheckboxGroupProps extends Omit<RacCheckboxGroupProps, 'className' | 'children'> {
  /** Visible group label. */
  label: string;
  help?: string;
  children: ReactNode;
  className?: string;
}

/** Labelled group of checkboxes (a role="group" named by the label). */
export function CheckboxGroup({ label, help, children, className, ...rest }: CheckboxGroupProps) {
  return (
    <RacCheckboxGroup {...rest} className={joinClasses(styles.group, className)}>
      <Label className={styles.groupLabel}>{label}</Label>
      {help ? (
        <Text slot="description" className={styles.help}>
          {help}
        </Text>
      ) : null}
      {children}
    </RacCheckboxGroup>
  );
}
