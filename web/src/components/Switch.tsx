import { forwardRef, useId } from 'react';
import { Switch as RacSwitch, type SwitchProps as RacSwitchProps } from 'react-aria-components';
import { joinClasses } from './classNames';
import styles from './Switch.module.css';
import hidden from './visuallyHidden.module.css';

export interface SwitchProps extends Omit<RacSwitchProps, 'className' | 'children'> {
  /** Visible label; the accessible name. */
  label: string;
  /**
   * The track alone (a table cell whose column header says what it is): the label stays the
   * accessible name but is visually hidden.
   */
  hideLabel?: boolean;
  /** Description under the label; linked with aria-describedby. */
  description?: string;
  className?: string;
}

/**
 * Label and description on the left, the track on the right (CD1.4 wireframes). The thumb's side and its fill
 * show the state, the switch role says it (ADR 0119). `hideLabel` draws the track alone (libraries LB-10).
 */
export const Switch = forwardRef<HTMLLabelElement, SwitchProps>(function Switch(
  { label, description, hideLabel = false, className, ...rest },
  ref,
) {
  const descriptionId = useId();
  const labelId = useId();

  return (
    <RacSwitch
      ref={ref}
      aria-labelledby={labelId}
      aria-describedby={description ? descriptionId : undefined}
      className={joinClasses(styles.switch, hideLabel && styles.compact, className)}
      {...rest}
    >
      {() => (
        <>
          <span className={styles.text}>
            <span id={labelId} className={hideLabel ? hidden.visuallyHidden : styles.label}>
              {label}
            </span>
            {description ? (
              <span id={descriptionId} className={styles.description}>
                {description}
              </span>
            ) : null}
          </span>
          <span className={styles.control}>
            <span className={styles.track} aria-hidden="true">
              <span className={styles.thumb} />
            </span>
          </span>
        </>
      )}
    </RacSwitch>
  );
});
