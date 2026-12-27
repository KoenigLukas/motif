import type { ReactNode, Ref } from 'react';
import { Button as RacButton, Link as RacLink } from 'react-aria-components';
import { ChevronRightIcon } from '../icons';
import { joinClasses } from './classNames';
import { RowMenu, type RowMenuProps } from './RowMenu';
import styles from './SettingRow.module.css';

export interface SettingRowsProps {
  /** Name of the list; inside a `SectionPane` its heading, by `labelledBy`. */
  readonly label?: string;
  readonly labelledBy?: string;
  /** `SettingRow`s. */
  readonly children: ReactNode;
  readonly className?: string;
}

/** Rows of a pane between hairlines: settings, speakers, users. The list itself has no surface. */
export function SettingRows({ label, labelledBy, children, className }: SettingRowsProps) {
  return (
    // Safari forgets a list without bullets; the role keeps it.
    // eslint-disable-next-line jsx-a11y/no-redundant-roles
    <ul role="list" aria-label={label} aria-labelledby={labelledBy} className={joinClasses(styles.rows, className)}>
      {children}
    </ul>
  );
}

interface RowWords {
  /** A face, a cabinet, a cover; a plain glyph gets its tile with `leadTile`. */
  readonly lead?: ReactNode;
  /** Draws the lead on a small tile of glass. */
  readonly leadTile?: boolean;
  readonly title: ReactNode;
  /** One soft line under the title; an exception, not what the picture says already. */
  readonly note?: ReactNode;
  /** `quiet`: over or not in force. `bad`: the note tells a fault. Say it in the note too. */
  readonly tone?: 'quiet' | 'bad';
  /** The control or value at the end: a switch, a button, a slider, a time. It drops below the words when there is no room. */
  readonly end?: ReactNode;
  /** Something to look at before the arrow, for example the faces of a group; never a control. */
  readonly glance?: ReactNode;
  readonly menu?: Pick<RowMenuProps, 'label' | 'items' | 'onAction' | 'onOpenChange' | 'isDisabled' | 'triggerProps'>;
  /** What opened from this row, over its whole width, for example the result of a check. */
  readonly below?: ReactNode;
  readonly className?: string;
}

/** A row opens a page (`to`), does something (`onPress`), or neither. */
export type SettingRowProps = RowWords &
  (
    | { readonly to?: undefined; readonly onPress?: undefined; readonly opensRef?: undefined }
    | { readonly to: string; readonly onPress?: undefined; readonly opensRef?: Ref<HTMLAnchorElement> }
    | { readonly to?: undefined; readonly onPress: () => void; readonly opensRef?: Ref<HTMLButtonElement> }
  );

/** One row of `SettingRows`. A row that opens something is one large target, with an arrow while no control stands at its end. */
export function SettingRow({ lead, leadTile = false, title, note, tone, end, glance, menu, below, className, to, onPress, opensRef }: SettingRowProps) {
  const isOpener = to !== undefined || onPress !== undefined;
  const words = (
    <>
      {lead ? <span className={joinClasses(styles.lead, leadTile && styles.tile)}>{lead}</span> : null}
      <span className={styles.words}>
        <span className={styles.title}>{title}</span>
        {note ? <> <span className={styles.note}>{note}</span></> : null}
      </span>
      {glance}
      {isOpener && !end ? <ChevronRightIcon size="sm" className={styles.chevron} /> : null}
    </>
  );
  return (
    <li className={joinClasses(styles.row, className)} data-tone={tone}>
      <div className={styles.line}>
        {to !== undefined ? (
          <RacLink ref={opensRef as Ref<HTMLAnchorElement>} href={to} className={joinClasses(styles.main, styles.opener)}>
            {words}
          </RacLink>
        ) : onPress !== undefined ? (
          <RacButton ref={opensRef as Ref<HTMLButtonElement>} onPress={onPress} className={joinClasses(styles.main, styles.opener)}>
            {words}
          </RacButton>
        ) : (
          <div className={styles.main}>{words}</div>
        )}
        {end || menu ? (
          <div className={styles.end}>
            {end}
            {menu ? <RowMenu {...menu} /> : null}
          </div>
        ) : null}
      </div>
      {below ? <div className={styles.below}>{below}</div> : null}
    </li>
  );
}
