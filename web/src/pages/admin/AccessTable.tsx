import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import {
  changeAccess,
  Checkbox,
  Link,
  provenanceText,
  RowMark,
  type AccessChange,
  type AccessValue,
  type ProvenanceSource,
} from '../../components';
import { joinClasses } from '../../components/classNames';
import vhStyles from '../../components/visuallyHidden.module.css';
import { CheckIcon, LockIcon } from '../../icons';
import styles from './AccessTable.module.css';

export interface AccessTableProps {
  /** Caption of the table, for example "Access to speakers". */
  readonly caption: string;
  /** Header of the first column: "Speaker", "Room". */
  readonly itemHeader: string;
  /** `AccessTableRow`s. */
  readonly children: ReactNode;
}

/** What somebody may use: one row per item with a tick for Play and one for Manage, at every width. */
export function AccessTable({ caption, itemHeader, children }: AccessTableProps) {
  const intl = useIntl();
  return (
    <table className={styles.table}>
      <caption className={vhStyles.visuallyHidden}>{caption}</caption>
      <thead>
        <tr>
          <th scope="col">{itemHeader}</th>
          <th scope="col">{intl.formatMessage({ id: 'admin.access.colPlay' })}</th>
          <th scope="col">{intl.formatMessage({ id: 'admin.access.colManage' })}</th>
        </tr>
      </thead>
      {children}
    </table>
  );
}

/** One place a right comes from, with which of the two it gives. */
export interface AccessSource extends ProvenanceSource {
  readonly play: boolean;
  readonly manage: boolean;
}

export interface AccessTableRowProps {
  readonly name: string;
  /** Page of the item; the name is plain text without it. */
  readonly href?: string;
  /** One soft line: "Room Patio", "3 speakers". The mark of an unsaved change takes its place, so no row jumps. */
  readonly secondary?: string;
  /** The item's symbol; decorative. */
  readonly leading: ReactNode;
  /** The grant itself, the only part that can be changed here. */
  readonly value: AccessValue;
  readonly onChange: (change: AccessChange) => void;
  readonly isUnsaved: boolean;
  readonly isDisabled: boolean;
  /**
   * Where the saved access comes from, the direct grant included (ER-2). What a group, a room or a speaker group
   * gives stands under the name as locked ticks, since it can only be changed there.
   */
  readonly sources?: readonly AccessSource[];
}

/** One item with its two ticks (GE-2, GE-3), and below it what it also gets from elsewhere. */
export function AccessTableRow({
  name, href, secondary, leading, value, onChange, isUnsaved, isDisabled, sources = [],
}: AccessTableRowProps) {
  const intl = useIntl();
  const play = intl.formatMessage({ id: 'components.rights.canPlay' });
  const manage = intl.formatMessage({ id: 'components.rights.canManage' });
  const hasLocked = sources.some((source) => source.kind !== 'direct');
  const tick = (right: 'play' | 'manage', label: string) => (
    <td>
      <Checkbox
        className={styles.tick}
        aria-label={intl.formatMessage({ id: 'components.accessMatrix.checkboxName' }, { right: label, name })}
        isSelected={value[right]}
        isDisabled={isDisabled}
        onChange={(checked) => onChange(changeAccess(value, right, checked))}
      />
    </td>
  );
  return (
    <tbody className={styles.item} data-unsaved={isUnsaved ? '' : undefined}>
      <tr>
        <th scope="row">
          <span className={styles.head}>
            <span className={styles.leading} aria-hidden="true">
              {leading}
            </span>
            <span className={styles.words}>
              {href ? (
                <Link variant="inline" href={href} className={styles.name}>
                  {name}
                </Link>
              ) : (
                <span>{name}</span>
              )}
              {isUnsaved ? (
                <RowMark kind="unsaved" className={styles.mark} />
              ) : secondary ? (
                <span className={styles.secondary}>{secondary}</span>
              ) : null}
            </span>
          </span>
        </th>
        {tick('play', play)}
        {tick('manage', manage)}
      </tr>
      {sources.length > 0 ? (
        <tr className={hasLocked ? undefined : vhStyles.visuallyHidden}>
          <td colSpan={3} className={styles.from}>
            {/* What the item gives in all, for screen readers; the ticks show it. */}
            {sources.some((source) => source.play) ? <span className={vhStyles.visuallyHidden}>{play}</span> : null}
            {sources.some((source) => source.manage) ? <span className={vhStyles.visuallyHidden}>{manage}</span> : null}
            <ul className={styles.sources}>
              {sources.map((source, index) => (
                <SourceLine key={`${source.kind}:${source.name ?? ''}:${index}`} source={source} isFirst={index === 0} />
              ))}
            </ul>
          </td>
        </tr>
      ) : null}
    </tbody>
  );
}

function SourceLine({ source, isFirst }: { readonly source: AccessSource; readonly isFirst: boolean }) {
  const intl = useIntl();
  const text = provenanceText(intl, source);
  const lockedTick = (isGiven: boolean) => (
    <span className={joinClasses(styles.locked, isGiven && styles.given)} aria-hidden="true">
      {isGiven ? <CheckIcon size="sm" strokeWidth={3} /> : null}
    </span>
  );
  return (
    // The direct grant is the row's own ticks: only screen readers get the words.
    <li className={source.kind === 'direct' ? vhStyles.visuallyHidden : styles.source}>
      {isFirst ? null : (
        <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'admin.effective.joiner' })}</span>
      )}
      <span className={styles.via}>
        <LockIcon size="sm" className={styles.lock} />
        {source.href ? (
          <Link variant="inline" href={source.href} className={styles.viaLink}>
            {text}
          </Link>
        ) : (
          <span>{text}</span>
        )}
        {source.rights ? <span className={vhStyles.visuallyHidden}> {source.rights}</span> : null}
      </span>
      {lockedTick(source.play)}
      {lockedTick(source.manage)}
    </li>
  );
}
