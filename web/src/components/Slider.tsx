import { useId } from 'react';
import { useIntl } from 'react-intl';
import {
  Label,
  Slider as RacSlider,
  SliderOutput,
  SliderThumb,
  SliderTrack,
} from 'react-aria-components';
import { joinClasses } from './classNames';
import styles from './Slider.module.css';
import vhStyles from './visuallyHidden.module.css';

export interface SliderProps {
  /** Visible label, for example "Saved volume". */
  label: string;
  /** Draws no label where the heading right above says the same words; it stays the accessible name. */
  isLabelHidden?: boolean;
  /** Current value 0 to 100. */
  value: number;
  /** Fires while dragging or stepping. */
  onChange?: (value: number) => void;
  /** Fires when a drag ends or a key step is made; commit to the server here. */
  onChangeEnd?: (value: number) => void;
  isDisabled?: boolean;
  /** Reason shown as text under a disabled slider (SK-13). */
  disabledReason?: string;
  /** Status text next to the value, for example "Saving...". Announced politely. */
  statusText?: string;
  className?: string;
}

/**
 * Volume slider 0 to 100, step 1. Keyboard (React Aria): arrows step 1, PageUp and PageDown step 10, Home and
 * End jump to the ends. The value is always visible as text ("40", or "Muted" at 0).
 */
export function Slider({
  label,
  isLabelHidden = false,
  value,
  onChange,
  onChangeEnd,
  isDisabled = false,
  disabledReason,
  statusText,
  className,
}: SliderProps) {
  const intl = useIntl();
  const reasonId = useId();
  const showReason = isDisabled && Boolean(disabledReason);

  return (
    <RacSlider
      minValue={0}
      maxValue={100}
      step={1}
      value={value}
      onChange={(v) => onChange?.(v)}
      onChangeEnd={(v) => onChangeEnd?.(v)}
      isDisabled={isDisabled}
      aria-describedby={showReason ? reasonId : undefined}
      className={joinClasses(styles.slider, className)}
    >
      <div className={styles.head}>
        <Label className={isLabelHidden ? vhStyles.visuallyHidden : styles.label}>{label}</Label>
        <span className={styles.readout}>
          <SliderOutput>
            {({ state }) =>
              state.values[0] === 0
                ? intl.formatMessage({ id: 'components.slider.muted' })
                : intl.formatNumber(state.values[0] ?? 0)}
          </SliderOutput>
          <span role="status" className={styles.status}>
            {statusText ?? ''}
          </span>
        </span>
      </div>
      <SliderTrack className={styles.track}>
        {({ state }) => (
          <>
            <div className={styles.fill} style={{ width: `${state.getThumbPercent(0) * 100}%` }} />
            <SliderThumb className={styles.thumb} />
          </>
        )}
      </SliderTrack>
      {showReason ? (
        <p id={reasonId} className={styles.reason}>
          {disabledReason}
        </p>
      ) : null}
    </RacSlider>
  );
}
