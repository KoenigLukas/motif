import { useId } from 'react';
import { useIntl } from 'react-intl';
import { Label, Radio, RadioGroup } from 'react-aria-components';
import { Button } from './Button';
import { EntityIcon } from './EntityIcon';
import { joinClasses } from './classNames';
import styles from './SourceToggle.module.css';
import vhStyles from './visuallyHidden.module.css';

export type PlaybackSourceKind = 'bluetooth' | 'files';

/** The Files option (browse-library BL-1): selectable, or disabled with its reason and an optional Retry. */
export interface SourceToggleFiles {
  /** What Files plays (for a screen reader), or why it cannot be chosen (shown too). */
  readonly description: string;
  readonly isDisabled?: boolean;
  /** Draws Retry under the group (the libraries could not be loaded). */
  readonly onRetry?: () => void;
}

export interface SourceToggleProps {
  value: PlaybackSourceKind;
  onChange: (value: PlaybackSourceKind) => void;
  /** Disables the whole group and Retry, for example while Starting (SP-11). */
  isDisabled?: boolean;
  /** Left out when the user has no library to play from: nothing of Files is rendered (start-playback SP-9). */
  files?: SourceToggleFiles;
  className?: string;
}

/** Where the music comes from (start-playback SP-6, browse-library BL-1): one large glass tile per source, a radio group. */
export function SourceToggle({ value, onChange, isDisabled = false, files, className }: SourceToggleProps) {
  const intl = useIntl();
  const id = useId();
  const bluetoothDescId = `${id}-bluetooth-desc`;
  const filesDescId = `${id}-files-desc`;
  const isFilesOff = files?.isDisabled === true;
  return (
    <div className={joinClasses(styles.sources, className)}>
      <RadioGroup
        value={value}
        onChange={(next) => onChange(next as PlaybackSourceKind)}
        isDisabled={isDisabled}
        orientation="horizontal"
        className={styles.tiles}
      >
        <Label className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'components.sourceToggle.label' })}</Label>
        {files ? (
          <Radio value="files" isDisabled={isFilesOff} aria-describedby={filesDescId} className={styles.tile}>
            <EntityIcon kind="library" />
            <span>{intl.formatMessage({ id: 'components.sourceToggle.files' })}</span>
          </Radio>
        ) : null}
        <Radio value="bluetooth" aria-describedby={bluetoothDescId} className={styles.tile}>
          <EntityIcon kind="bluetooth" />
          <span>{intl.formatMessage({ id: 'components.sourceToggle.bluetooth' })}</span>
        </Radio>
      </RadioGroup>
      <span id={bluetoothDescId} hidden>
        {intl.formatMessage({ id: 'components.sourceToggle.bluetoothDesc' })}
      </span>
      {files && !isFilesOff ? (
        <span id={filesDescId} hidden>
          {files.description}
        </span>
      ) : null}
      {files && isFilesOff ? (
        <div className={styles.off}>
          <span id={filesDescId}>{files.description}</span>
          {files.onRetry ? (
            <Button variant="secondary" isDisabled={isDisabled} onPress={files.onRetry}>
              {intl.formatMessage({ id: 'common.action.retry' })}
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
