import { useEffect, useId, useRef, type ReactNode } from 'react';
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

export interface VolumeSliderProps {
  /** Visible label, for example "This speaker's level". */
  label: string;
  /** Drawn in place of the label; the label stays the accessible name. */
  icon?: ReactNode;
  /** Extra text for assistive technology only, for example "for Grill". Appended to the accessible name. */
  srLabelSuffix?: string;
  /** Current value 0 to 100, as the server returned it. */
  value: number;
  /** Fires while dragging or stepping. */
  onChange?: (value: number) => void;
  /** Fires when a drag ends or a key step is made; send the request here. */
  onChangeEnd?: (value: number) => void;
  isDisabled?: boolean;
  /** Reason shown as text under a disabled slider. */
  disabledReason?: string;
  /** True while the request is in flight: shows "Saving..." next to the value (announced politely). */
  isSaving?: boolean;
  /** Text shown while saving; default "Saving...". The session sliders pass "Setting to 45...". */
  savingText?: string;
  /** The id of a text that describes the slider (read after its name), for example a row's output note. */
  descriptionId?: string;
  className?: string;
}

/**
 * Volume slider with a percent readout (change-volume CV-1). Keyboard (React Aria): arrows step 1, PageUp and
 * PageDown step 10, Home and End jump to 0 and 100. The value is also text: "40%", or "Muted" at 0.
 */
export function VolumeSlider({
  label,
  icon,
  srLabelSuffix,
  value,
  onChange,
  onChangeEnd,
  isDisabled = false,
  disabledReason,
  isSaving = false,
  savingText,
  descriptionId,
  className,
}: VolumeSliderProps) {
  const intl = useIntl();
  const reasonId = useId();
  const showReason = isDisabled && Boolean(disabledReason);
  // Q10: with a visible reason the slider is soft-disabled (aria-disabled, still focusable), not `disabled`.
  const soft = showReason;
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const input = inputRef.current;
    if (!input) {
      return;
    }
    if (soft) {
      input.setAttribute('aria-disabled', 'true');
    } else {
      input.removeAttribute('aria-disabled');
    }
  }, [soft]);

  return (
    <RacSlider
      minValue={0}
      maxValue={100}
      step={1}
      value={value}
      formatOptions={{ style: 'unit', unit: 'percent' }}
      onChange={(v) => {
        if (!soft) {
          onChange?.(v);
        }
      }}
      onChangeEnd={(v) => {
        if (!soft) {
          onChangeEnd?.(v);
        }
      }}
      isDisabled={isDisabled && !soft}
      aria-describedby={[showReason ? reasonId : null, descriptionId ?? null].filter(Boolean).join(' ') || undefined}
      className={joinClasses(styles.slider, soft ? styles.softDisabled : undefined, className)}
    >
      <div className={styles.head}>
        <Label className={styles.label}>
          {icon ? (
            <span className={styles.labelIcon} title={label}>
              {icon}
              <span className={vhStyles.visuallyHidden}>{label}</span>
            </span>
          ) : (
            label
          )}
          {srLabelSuffix ? (
            <>
              {' '}
              <span className={vhStyles.visuallyHidden}>{srLabelSuffix}</span>
            </>
          ) : null}
        </Label>
        <span className={styles.readout} data-slider-readout="">
          <SliderOutput>
            {({ state }) =>
              state.values[0] === 0
                ? intl.formatMessage({ id: 'components.slider.muted' })
                : intl.formatNumber((state.values[0] ?? 0) / 100, { style: 'percent' })}
          </SliderOutput>
          <span role="status" className={styles.status}>
            {isSaving ? (savingText ?? intl.formatMessage({ id: 'components.slider.saving' })) : ''}
          </span>
        </span>
      </div>
      <SliderTrack className={styles.track} data-slider-track="">
        {({ state }) => (
          <>
            <div className={styles.fill} style={{ width: `${state.getThumbPercent(0) * 100}%` }} />
            <SliderThumb className={styles.thumb} inputRef={inputRef} />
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
