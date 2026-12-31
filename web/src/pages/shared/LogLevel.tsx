import { useIntl } from 'react-intl';
import type { Schemas } from '../../api';
import { AlertErrorIcon, AlertInfoIcon, AlertWarningIcon } from '../../icons';
import styles from './LogLevel.module.css';

/** The level of a log line: its glyph and its word beside the colour. */
export function LogLevel({ level }: { readonly level: Schemas['LogLevel'] }) {
  const intl = useIntl();
  const Glyph = level === 'error' ? AlertErrorIcon : level === 'warning' ? AlertWarningIcon : AlertInfoIcon;
  return (
    <span className={styles.level} data-level={level}>
      <Glyph size="sm" />
      {intl.formatMessage({ id: `components.logViewer.level.${level}` })}
    </span>
  );
}
